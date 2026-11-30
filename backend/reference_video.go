package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image/jpeg"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	referenceVideoMaxBytes   = 40 << 20
	referenceVideoMaxSeconds = 120
	referenceVideoFrameCount = 4
	referenceVideoFrameEdge  = 1280
	referenceVideoFrameBytes = 1 << 20
	referenceVideoFormats    = "mov,matroska,webm,avi,mpegts,mpeg,ogg,flv"
)

type referenceVideoFrame struct {
	TimestampSeconds float64 `json:"timestampSeconds"`
	DataURL          string  `json:"dataUrl"`
}

type referenceVideoResult struct {
	Name            string                `json:"name"`
	DurationSeconds float64               `json:"durationSeconds"`
	Frames          []referenceVideoFrame `json:"frames"`
}

type referenceVideoService struct {
	active  chan struct{}
	timeout time.Duration
	tools   func() (string, string, error)
	run     func(context.Context, string, []string, int) ([]byte, []byte, error)
}

func newReferenceVideoService() *referenceVideoService {
	return &referenceVideoService{active: make(chan struct{}, 1), timeout: 45 * time.Second, tools: studioClipTools, run: runReferenceVideoCommand}
}

var referenceVideos = newReferenceVideoService()

func referenceVideoHandler(w http.ResponseWriter, r *http.Request) {
	referenceVideos.ServeHTTP(w, r)
}

func (s *referenceVideoService) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if !authorizeStudioClip(w, r, http.MethodPost) {
		return
	}
	select {
	case s.active <- struct{}{}:
		defer func() { <-s.active }()
	default:
		w.Header().Set("Retry-After", "3")
		http.Error(w, "Another video is being prepared. Wait for it to finish, then try again.", http.StatusTooManyRequests)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	// Include the upload in the deadline, so a stalled sender cannot hold the slot.
	controller := http.NewResponseController(w)
	deadline, _ := ctx.Deadline()
	_ = controller.SetReadDeadline(deadline)
	_ = controller.SetWriteDeadline(deadline)
	defer controller.SetReadDeadline(time.Time{})
	defer controller.SetWriteDeadline(time.Time{})
	r.Body = http.MaxBytesReader(w, r.Body, referenceVideoMaxBytes+(64<<10))
	stopClose := context.AfterFunc(ctx, func() { _ = r.Body.Close() })
	defer stopClose()
	fail := func(message string, status int) {
		if ctx.Err() != nil {
			message, status = "Video preparation stopped. Try a shorter clip or attach it again.", http.StatusRequestTimeout
		}
		http.Error(w, message, status)
	}
	if ctx.Err() != nil {
		fail("", 0)
		return
	}
	if r.ContentLength > referenceVideoMaxBytes+(64<<10) {
		fail("Choose a video no larger than 40 MB.", http.StatusRequestEntityTooLarge)
		return
	}
	ffmpeg, ffprobe, err := s.tools()
	if err != nil {
		fail("Video references need FFmpeg and ffprobe. Enable local video tools in Studio, or install them and try again.", http.StatusServiceUnavailable)
		return
	}
	reader, err := r.MultipartReader()
	if err != nil {
		fail("Attach one video file to continue.", http.StatusBadRequest)
		return
	}
	part, err := reader.NextPart()
	if err != nil || part.FormName() != "file" || part.FileName() == "" {
		fail("Attach one video file to continue.", http.StatusBadRequest)
		return
	}
	name := sanitizeAttachmentFilename(filepath.Base(strings.ReplaceAll(part.FileName(), "\\", "/")))
	if name == "" || len(name) > 255 {
		fail("Choose a video with a shorter filename.", http.StatusBadRequest)
		return
	}
	file, err := os.CreateTemp("", "glowbom-video-reference-*")
	if err != nil {
		fail("Could not prepare the video. Check free disk space and try again.", http.StatusInternalServerError)
		return
	}
	defer os.Remove(file.Name())
	size, copyErr := io.Copy(file, io.LimitReader(&referenceVideoReader{ctx: ctx, reader: part}, referenceVideoMaxBytes+1))
	closeErr := file.Close()
	if size > referenceVideoMaxBytes {
		fail("Choose a video no larger than 40 MB.", http.StatusRequestEntityTooLarge)
		return
	}
	if copyErr != nil || closeErr != nil || size == 0 {
		fail("Could not read the video. Attach it again.", http.StatusBadRequest)
		return
	}
	if _, err = reader.NextPart(); err != io.EOF {
		fail("Attach only one video file at a time.", http.StatusBadRequest)
		return
	}
	info, err := s.probe(ctx, ffprobe, file.Name())
	if err != nil {
		fail(err.Error(), http.StatusUnprocessableEntity)
		return
	}
	result := referenceVideoResult{Name: name, DurationSeconds: info.DurationSeconds, Frames: make([]referenceVideoFrame, 0, referenceVideoFrameCount)}
	for i := 0; i < referenceVideoFrameCount; i++ {
		at := info.DurationSeconds * (float64(i) + 0.5) / referenceVideoFrameCount
		// Keep the final seek before the last possible frame in low-frame-rate clips.
		at = math.Min(at, math.Max(0, info.DurationSeconds-1/info.frameRate))
		frame, err := s.frame(ctx, ffmpeg, file.Name(), at, info.DurationSeconds)
		if err != nil {
			fail(err.Error(), http.StatusUnprocessableEntity)
			return
		}
		result.Frames = append(result.Frames, frame)
	}
	if ctx.Err() != nil {
		fail("", 0)
		return
	}
	writeJSON(w, result)
}

type referenceVideoReader struct {
	ctx    context.Context
	reader io.Reader
}

func (r *referenceVideoReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.reader.Read(p)
}

func runReferenceVideoCommand(ctx context.Context, executable string, args []string, limit int) ([]byte, []byte, error) {
	cmd := studioClipCommand(ctx, executable, args...)
	cmd.WaitDelay = time.Second
	configureCursorCancellation(cmd)
	output, stderr := &studioClipBoundedOutput{limit: limit}, &studioClipBoundedOutput{limit: 32 << 10}
	cmd.Stdout, cmd.Stderr = output, stderr
	err := cmd.Run()
	if ctx.Err() != nil {
		return nil, nil, ctx.Err()
	}
	if err != nil || output.overflow || stderr.overflow {
		return nil, nil, errors.New("The video could not be decoded within the reference limits. Try a shorter MP4 or WebM clip.")
	}
	return output.data, stderr.data, nil
}

func referenceVideoInputOptions() []string {
	return []string{"-threads", "1", "-max_alloc", "67108864", "-max_pixels", "8294400", "-protocol_whitelist", "file,pipe", "-format_whitelist", referenceVideoFormats, "-probesize", "4194304", "-analyzeduration", "5000000"}
}

func (s *referenceVideoService) probe(ctx context.Context, executable, path string) (studioClipMediaInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	args := append([]string{"-v", "error"}, referenceVideoInputOptions()...)
	args = append(args, "-show_entries", "stream=codec_type,width,height,duration,avg_frame_rate,r_frame_rate:stream_disposition=attached_pic:format=duration,format_name", "-of", "json", path)
	data, _, err := s.run(ctx, executable, args, 32<<10)
	if err != nil {
		return studioClipMediaInfo{}, errors.New("Could not inspect this video. Try a shorter MP4 or WebM clip.")
	}
	return parseReferenceVideoInfo(data)
}

func parseReferenceVideoInfo(data []byte) (studioClipMediaInfo, error) {
	var metadata struct {
		Streams []struct {
			CodecType   string `json:"codec_type"`
			Width       int    `json:"width"`
			Height      int    `json:"height"`
			Duration    string `json:"duration"`
			AverageRate string `json:"avg_frame_rate"`
			FrameRate   string `json:"r_frame_rate"`
			Disposition struct {
				AttachedPic int `json:"attached_pic"`
			} `json:"disposition"`
		} `json:"streams"`
		Format struct {
			Duration string `json:"duration"`
			Name     string `json:"format_name"`
		} `json:"format"`
	}
	invalid := errors.New("Choose a valid MP4, MOV, WebM, MKV, AVI, MPEG, Ogg, or FLV video.")
	if len(data) > 32<<10 || json.Unmarshal(data, &metadata) != nil || len(metadata.Streams) > 16 {
		return studioClipMediaInfo{}, invalid
	}
	allowed := false
	for _, format := range strings.Split(metadata.Format.Name, ",") {
		for _, supported := range strings.Split(referenceVideoFormats, ",") {
			allowed = allowed || format == supported
		}
	}
	if !allowed {
		return studioClipMediaInfo{}, invalid
	}
	info := studioClipMediaInfo{}
	info.DurationSeconds, _ = strconv.ParseFloat(metadata.Format.Duration, 64)
	for _, stream := range metadata.Streams {
		if stream.CodecType != "video" || stream.Disposition.AttachedPic != 0 {
			continue
		}
		if stream.Width < 2 || stream.Height < 2 || stream.Width > 4096 || stream.Height > 4096 || int64(stream.Width)*int64(stream.Height) > 3840*2160 {
			return studioClipMediaInfo{}, errors.New("Choose a video no larger than 4K, with each side at most 4096 pixels.")
		}
		rate := referenceVideoRate(stream.AverageRate)
		declaredRate := referenceVideoRate(stream.FrameRate)
		if !studioClipFinite(rate) || rate <= 0 || rate > 120 || !studioClipFinite(declaredRate) || declaredRate < 0 || declaredRate > 120 {
			return studioClipMediaInfo{}, errors.New("Choose a video with a valid frame rate of 120 frames per second or less.")
		}
		if info.Width == 0 {
			info.Width, info.Height, info.frameRate = stream.Width, stream.Height, rate
		}
		if duration, err := strconv.ParseFloat(stream.Duration, 64); err == nil {
			if !studioClipFinite(duration) || duration <= 0 {
				return studioClipMediaInfo{}, invalid
			}
			info.DurationSeconds = math.Max(info.DurationSeconds, duration)
		}
	}
	if info.Width == 0 || !studioClipFinite(info.DurationSeconds) || info.DurationSeconds <= 0 {
		return studioClipMediaInfo{}, invalid
	}
	if info.DurationSeconds > referenceVideoMaxSeconds {
		return studioClipMediaInfo{}, errors.New("Choose a video no longer than 2 minutes.")
	}
	return info, nil
}

func referenceVideoRate(value string) float64 {
	numerator, denominator, found := strings.Cut(value, "/")
	n, _ := strconv.ParseFloat(numerator, 64)
	if !found {
		return n
	}
	d, _ := strconv.ParseFloat(denominator, 64)
	if d <= 0 {
		return 0
	}
	return n / d
}

var referenceVideoFrameTime = regexp.MustCompile(`\[Parsed_showinfo_[^\]]+\] n:\s*0\s+pts:\s*\S+\s+pts_time:([0-9.eE+-]+)`)

func (s *referenceVideoService) frame(ctx context.Context, executable, path string, at, duration float64) (referenceVideoFrame, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	args := append([]string{"-hide_banner", "-nostdin", "-v", "info"}, referenceVideoInputOptions()...)
	args = append(args, "-ss", strconv.FormatFloat(at, 'f', 6, 64), "-i", path, "-map", "0:V:0", "-frames:v", "1", "-an", "-sn", "-dn", "-filter_threads", "1",
		"-vf", "showinfo,scale=1280:1280:force_original_aspect_ratio=decrease:force_divisible_by=2,setsar=1", "-map_metadata", "-1", "-map_chapters", "-1",
		"-c:v", "mjpeg", "-threads", "1", "-q:v", "5", "-fps_mode", "passthrough", "-f", "image2pipe", "pipe:1")
	data, diagnostics, err := s.run(ctx, executable, args, referenceVideoFrameBytes)
	invalid := errors.New("Could not prepare a frame from this video. Try a shorter MP4 or WebM clip.")
	if err != nil || len(data) == 0 || len(data) > referenceVideoFrameBytes {
		return referenceVideoFrame{}, invalid
	}
	config, err := jpeg.DecodeConfig(bytes.NewReader(data))
	if err != nil || config.Width < 1 || config.Height < 1 || config.Width > referenceVideoFrameEdge || config.Height > referenceVideoFrameEdge {
		return referenceVideoFrame{}, invalid
	}
	if _, err := jpeg.Decode(bytes.NewReader(data)); err != nil {
		return referenceVideoFrame{}, invalid
	}
	match := referenceVideoFrameTime.FindSubmatch(diagnostics)
	if len(match) != 2 {
		return referenceVideoFrame{}, invalid
	}
	offset, err := strconv.ParseFloat(string(match[1]), 64)
	actual := at + offset
	if err != nil || !studioClipFinite(actual) || actual < 0 || actual > duration+0.001 {
		return referenceVideoFrame{}, invalid
	}
	return referenceVideoFrame{TimestampSeconds: math.Round(actual*1000) / 1000, DataURL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data)}, nil
}
