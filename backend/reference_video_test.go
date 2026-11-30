package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

const referenceVideoProbeFixture = `{"streams":[{"codec_type":"video","width":160,"height":90,"duration":"2.0","avg_frame_rate":"10/1","r_frame_rate":"10/1"}],"format":{"duration":"2.0","format_name":"mov,mp4,m4a,3gp,3g2,mj2"}}`

func referenceVideoTestRequest(t *testing.T, name string, data []byte) *http.Request {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(data); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, "/references/video", &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	return r
}

func referenceVideoTestService(t *testing.T) *referenceVideoService {
	t.Helper()
	t.Setenv("GLOWBOM_SERVER_TOKEN", "")
	t.Setenv("GLOWBY_SERVER_TOKEN", "")
	s := newReferenceVideoService()
	s.tools = func() (string, string, error) { return "ffmpeg-test", "ffprobe-test", nil }
	var jpegData bytes.Buffer
	if err := jpeg.Encode(&jpegData, image.NewRGBA(image.Rect(0, 0, 160, 90)), nil); err != nil {
		t.Fatal(err)
	}
	s.run = func(ctx context.Context, executable string, args []string, limit int) ([]byte, []byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, nil, err
		}
		if executable == "ffprobe-test" {
			return []byte(referenceVideoProbeFixture), nil, nil
		}
		return jpegData.Bytes(), []byte("[Parsed_showinfo_0 @ 0x123] n:   0 pts: 0 pts_time:0.05 duration: 1"), nil
	}
	return s
}

func TestReferenceVideoReturnsFourFramesAndCleansPrivateUpload(t *testing.T) {
	s := referenceVideoTestService(t)
	originalRun := s.run
	path, calls := "", 0
	s.run = func(ctx context.Context, executable string, args []string, limit int) ([]byte, []byte, error) {
		calls++
		joined := strings.Join(args, " ")
		if !strings.Contains(joined, "-protocol_whitelist file,pipe") || !strings.Contains(joined, "-format_whitelist "+referenceVideoFormats) || !strings.Contains(joined, "-threads 1") {
			t.Error("missing decoder limits", args)
		}
		if executable == "ffprobe-test" {
			path = args[len(args)-1]
			info, err := os.Stat(path)
			if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
				t.Fatal("upload is not private", info, err)
			}
			if filepath.Base(path) == "evil.mp4" {
				t.Fatal("user controlled upload path")
			}
		}
		return originalRun(ctx, executable, args, limit)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, referenceVideoTestRequest(t, `../../evil.mp4`, []byte("video bytes")))
	var result referenceVideoResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil {
		t.Fatal(w.Code, w.Body.String())
	}
	if result.Name != "evil.mp4" || result.DurationSeconds != 2 || len(result.Frames) != 4 || calls != 5 {
		t.Fatal("wrong result", result, calls)
	}
	for i, frame := range result.Frames {
		if !strings.HasPrefix(frame.DataURL, "data:image/jpeg;base64,") || frame.TimestampSeconds != float64(i)*0.5+0.3 {
			t.Fatal("frame mismatch", i, frame.TimestampSeconds)
		}
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("temporary upload remained", err)
	}
	if w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("missing cache protection")
	}
}

func TestReferenceVideoRejectsInvalidMediaMetadata(t *testing.T) {
	for name, data := range map[string]string{
		"malformed":              `{`,
		"playlist":               strings.Replace(referenceVideoProbeFixture, "mov,mp4,m4a,3gp,3g2,mj2", "hls", 1),
		"too long":               strings.ReplaceAll(referenceVideoProbeFixture, "2.0", "120.001"),
		"nonfinite":              strings.ReplaceAll(referenceVideoProbeFixture, "2.0", "NaN"),
		"negative":               strings.ReplaceAll(referenceVideoProbeFixture, "2.0", "-1"),
		"huge edge":              strings.Replace(referenceVideoProbeFixture, `"width":160`, `"width":10000000`, 1),
		"too many pixels":        strings.Replace(strings.Replace(referenceVideoProbeFixture, `"width":160`, `"width":4096`, 1), `"height":90`, `"height":2160`, 1),
		"fast":                   strings.ReplaceAll(referenceVideoProbeFixture, "10/1", "121/1"),
		"bad fps":                strings.ReplaceAll(referenceVideoProbeFixture, "10/1", "0/0"),
		"nonfinite declared fps": strings.Replace(referenceVideoProbeFixture, `"r_frame_rate":"10/1"`, `"r_frame_rate":"NaN"`, 1),
		"audio only":             strings.Replace(referenceVideoProbeFixture, `"video"`, `"audio"`, 1),
		"cover image":            strings.Replace(referenceVideoProbeFixture, `"codec_type":"video"`, `"codec_type":"video","disposition":{"attached_pic":1}`, 1),
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseReferenceVideoInfo([]byte(data)); err == nil {
				t.Fatal("invalid metadata accepted")
			}
		})
	}
	if _, err := parseReferenceVideoInfo([]byte(referenceVideoProbeFixture)); err != nil {
		t.Fatal(err)
	}
}

func TestReferenceVideoRejectsExtraPartsAndNonMultipartInputs(t *testing.T) {
	s := referenceVideoTestService(t)
	s.run = func(context.Context, string, []string, int) ([]byte, []byte, error) {
		t.Error("invalid upload reached decoder")
		return nil, nil, nil
	}
	for _, body := range []string{`{"videoPath":"/etc/passwd"}`, `{"url":"https://example.com/video.mp4"}`} {
		w := httptest.NewRecorder()
		s.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/references/video", strings.NewReader(body)))
		if w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	for _, name := range []string{"first.mp4", "second.mp4"} {
		part, _ := writer.CreateFormFile("file", name)
		part.Write([]byte("video"))
	}
	writer.Close()
	r := httptest.NewRequest(http.MethodPost, "/references/video", &body)
	r.Header.Set("Content-Type", writer.FormDataContentType())
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 400 {
		t.Fatal(w.Code)
	}
	for _, name := range []string{"empty.mp4", strings.Repeat("x", 256)} {
		w = httptest.NewRecorder()
		s.ServeHTTP(w, referenceVideoTestRequest(t, name, nil))
		if w.Code != 400 {
			t.Fatal(w.Code)
		}
	}
}

type referenceVideoZeroReader struct{}

func (referenceVideoZeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func TestReferenceVideoStreamsSizeLimitBeforeDecoder(t *testing.T) {
	s := referenceVideoTestService(t)
	s.run = func(context.Context, string, []string, int) ([]byte, []byte, error) {
		t.Error("oversized upload decoded")
		return nil, nil, nil
	}
	reader := io.MultiReader(strings.NewReader("--bounded\r\nContent-Disposition: form-data; name=\"file\"; filename=\"large.mp4\"\r\n\r\n"), io.LimitReader(referenceVideoZeroReader{}, referenceVideoMaxBytes+1), strings.NewReader("\r\n--bounded--\r\n"))
	r := httptest.NewRequest(http.MethodPost, "/references/video", reader)
	r.Header.Set("Content-Type", "multipart/form-data; boundary=bounded")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 413 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestReferenceVideoCancellationReleasesSlotAndRemovesUpload(t *testing.T) {
	s := referenceVideoTestService(t)
	started := make(chan string, 1)
	s.run = func(ctx context.Context, _ string, args []string, _ int) ([]byte, []byte, error) {
		started <- args[len(args)-1]
		<-ctx.Done()
		return nil, nil, ctx.Err()
	}
	ctx, cancel := context.WithCancel(context.Background())
	r := referenceVideoTestRequest(t, "clip.mp4", []byte("video")).WithContext(ctx)
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { w := httptest.NewRecorder(); s.ServeHTTP(w, r); done <- w }()
	path := <-started
	w := httptest.NewRecorder()
	s.ServeHTTP(w, referenceVideoTestRequest(t, "clip.mp4", []byte("video")))
	if w.Code != 429 {
		t.Fatal("concurrent request did not fail quickly", w.Code)
	}
	cancel()
	select {
	case response := <-done:
		if response.Code != 408 {
			t.Fatal(response.Code)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not stop decoder")
	}
	if len(s.active) != 0 {
		t.Fatal("slot remained busy")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("upload remained after cancel", err)
	}
}

func TestReferenceVideoTimeoutAndMalformedFramesAreSafe(t *testing.T) {
	s := referenceVideoTestService(t)
	s.timeout = 15 * time.Millisecond
	s.run = func(ctx context.Context, _ string, _ []string, _ int) ([]byte, []byte, error) {
		<-ctx.Done()
		return nil, nil, fmt.Errorf("private /path secret: %w", ctx.Err())
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, referenceVideoTestRequest(t, "clip.mp4", []byte("video")))
	if w.Code != 408 || strings.Contains(w.Body.String(), "secret") {
		t.Fatal(w.Code, w.Body.String())
	}
	s = referenceVideoTestService(t)
	originalRun := s.run
	s.run = func(ctx context.Context, executable string, args []string, limit int) ([]byte, []byte, error) {
		if executable == "ffprobe-test" {
			return originalRun(ctx, executable, args, limit)
		}
		return []byte("not a jpeg"), nil, nil
	}
	w = httptest.NewRecorder()
	s.ServeHTTP(w, referenceVideoTestRequest(t, "clip.mp4", []byte("video")))
	if w.Code != 422 {
		t.Fatal(w.Code, w.Body.String())
	}
}

func TestReferenceVideoAuthorizesBeforeReading(t *testing.T) {
	s := referenceVideoTestService(t)
	t.Setenv("GLOWBOM_SERVER_TOKEN", "reference-test")
	var calls atomic.Int32
	s.tools = func() (string, string, error) { calls.Add(1); return "", "", nil }
	for _, kind := range []string{"token", "origin", "cross-site", "method"} {
		r := referenceVideoTestRequest(t, "clip.mp4", []byte("video"))
		r.Header.Set("X-Glowbom-Token", "reference-test")
		switch kind {
		case "token":
			r.Header.Del("X-Glowbom-Token")
		case "origin":
			r.Header.Set("Origin", "https://untrusted.example")
		case "cross-site":
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		case "method":
			r.Method = http.MethodGet
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code < 400 {
			t.Fatal(kind, w.Code)
		}
	}
	if calls.Load() != 0 {
		t.Fatal("unauthorized request prepared media")
	}
}

func TestReferenceVideoRealTinyClip(t *testing.T) {
	ffmpeg, ffprobe, err := studioClipTools()
	if err != nil {
		t.Skip("FFmpeg and ffprobe are not installed")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	path := filepath.Join(t.TempDir(), "clip.mp4")
	cmd := exec.CommandContext(ctx, ffmpeg, "-v", "error", "-f", "lavfi", "-i", "testsrc2=size=160x90:rate=10", "-t", "2", "-threads", "1", "-c:v", "mpeg4", path)
	if err := cmd.Run(); err != nil {
		t.Fatal("could not make tiny test clip", err)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s := referenceVideoTestService(t)
	s.tools = func() (string, string, error) { return ffmpeg, ffprobe, nil }
	s.run = runReferenceVideoCommand
	w := httptest.NewRecorder()
	s.ServeHTTP(w, referenceVideoTestRequest(t, "clip.mp4", data))
	var result referenceVideoResult
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || len(result.Frames) != 4 {
		t.Fatal(w.Code, w.Body.String())
	}
	for i, frame := range result.Frames {
		if frame.TimestampSeconds < 0 || frame.TimestampSeconds > 2 || (i > 0 && frame.TimestampSeconds <= result.Frames[i-1].TimestampSeconds) {
			t.Fatal("invalid real sample times", result)
		}
	}
}

func TestReferenceVideoProcessHelper(t *testing.T) {
	mode := os.Args[len(os.Args)-1]
	switch mode {
	case "reference-output":
		os.Stdout.Write(bytes.Repeat([]byte("private-output"), 10000))
		os.Exit(0)
	case "reference-diagnostics":
		os.Stderr.Write(bytes.Repeat([]byte("private-diagnostics"), 10000))
		os.Exit(0)
	case "reference-wait":
		time.Sleep(10 * time.Second)
		os.Exit(0)
	}
}

func TestReferenceVideoCommandBoundsAndCancellation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"reference-output", "reference-diagnostics"} {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		data, diagnostics, err := runReferenceVideoCommand(ctx, executable, []string{"-test.run=^TestReferenceVideoProcessHelper$", "--", mode}, 64)
		cancel()
		if err == nil || len(data) != 0 || len(diagnostics) != 0 || strings.Contains(err.Error(), "private-") {
			t.Fatal("unbounded process output exposed", err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	started := time.Now()
	_, _, err = runReferenceVideoCommand(ctx, executable, []string{"-test.run=^TestReferenceVideoProcessHelper$", "--", "reference-wait"}, 64)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(started) > 2*time.Second {
		t.Fatal("child process ignored deadline", err)
	}
}
