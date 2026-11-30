package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"os/signal"
	"time"
)

const imageUsage = `Usage: glowbom generate-image [options] "Describe the image"

Options may appear before or after the prompt:
  --ref FILE_OR_HTTPS_URL  Add a reference image; repeat for multiple images
  --output PATH           Save to a new file or an existing directory
  --format png|jpg|webp   Requested format (default: png)
  --source MODEL         Image model (default: flux)
  --quality fast|high    Flux reference quality (default: fast)
  --request-id ID        Check a previously issued ElevenLabs request ID

Image models:
  flux                   Flux
  nano-banana            Nano Banana 2
  nano-banana-2-lite      Nano Banana 2 Lite
  gpt-image-2.5-flare     GPT Image 2.5 Flare
  grok-imagine-image-2.0  Grok Imagine Image 2.0

Saves to the current directory by default, without overwriting existing files.
Flux fast and Grok accept up to 5 references. Other models accept up to 8.
Nano Banana 2 Lite, GPT Image 2.5 Flare, and Grok return the native image
format. Use the default format and quality for these models.
Nano Banana 2 Lite and GPT Image 2.5 Flare use 16.08 Glowbom credits per image.
Grok reserves 9.6 credits per square 1K image plus 2.4 per reference.
Starting a new generation after an interrupted request can cost credits again.
Generation uses your Glowbom account allowance. Sign in with glowbom login first.
`

const elevenLabsImageAllowanceUSD = 0.0804

type imageGenerationResult struct {
	Image string `json:"image"`
	Usage struct {
		Status string   `json:"status"`
		Cost   *float64 `json:"cost"`
	} `json:"usage"`
}

type imageGenerationError struct {
	status    int
	retrySafe bool
	code      string
}

func (e *imageGenerationError) Error() string {
	switch e.code {
	case "image_model_unavailable":
		return "the Glowbom service has not enabled this image model"
	case "image_pricing_unavailable":
		return "the Glowbom service has not configured pricing for this image model"
	case "image_provider_unavailable":
		return "the Glowbom service cannot access this image provider; try again after its connection is configured"
	case "image_request_pending":
		return "image generation is still in progress; allowance may remain reserved"
	case "image_result_unavailable":
		return "the image was generated, but its result could not be retrieved"
	case "image_request_unconfirmed":
		return "the original image charge is unconfirmed. Check glowbom account before starting another paid generation"
	case "image_result_not_saved":
		return "the original image was charged and its result cannot be recovered. A new generation costs credits again"
	case "image_request_released":
		return "the original image charge was released. Omit --request-id to start a new generation"
	case "request_id_required":
		return "this hosted service requires an older image request format. Update the hosted service to use this CLI for new ElevenLabs images"
	case "image_request_conflict":
		return "the request ID conflicts with an earlier request; use its original prompt, references, and options"
	case "image_option_unsupported":
		return "the selected image model does not support these options; transparent backgrounds require flux or nano-banana"
	}
	switch e.status {
	case http.StatusAccepted:
		return "image generation is still in progress; allowance may remain reserved"
	case http.StatusUnauthorized:
		return "your sign-in was not accepted; run glowbom login again"
	case http.StatusForbidden:
		return "image generation was denied; check your account allowance with glowbom account"
	case http.StatusBadRequest, http.StatusUnprocessableEntity:
		return "the image request was rejected; check the prompt, reference images, and selected options"
	case http.StatusConflict:
		return "the request ID conflicts with an earlier request; use its original prompt, references, and options"
	case http.StatusRequestEntityTooLarge:
		return "the image request is too large; use fewer or smaller reference images"
	case http.StatusTooManyRequests:
		return "image generation was rate limited; wait before trying again"
	case http.StatusNotFound, http.StatusMethodNotAllowed:
		return "the image generation endpoint is unavailable"
	default:
		if e.retrySafe {
			return "image generation failed without a provider charge; repeat the command without --request-id to start a new request"
		}
		return "could not confirm image generation; allowance may have been used. Check glowbom account before trying again"
	}
}

func imageResumeError(err error, requestID string) error {
	return fmt.Errorf("%w. To check an older saved job, repeat the same command with --request-id %s and the original prompt, references, and model", err, requestID)
}

// Generation may spend credits. Never replay a request after an uncertain result.
func (c *accountClient) requestImage(ctx context.Context, token string, body map[string]any) (imageGenerationResult, error) {
	var result imageGenerationResult
	data, err := json.Marshal(body)
	if err != nil {
		return result, errors.New("could not prepare the image request")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.config.APIURL+"/generateImage", bytes.NewReader(data))
	if err != nil {
		return result, errors.New("invalid image API address")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	client := *c.http
	client.Timeout = 10 * time.Minute
	client.Jar = nil
	client.CheckRedirect = func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return result, &imageGenerationError{}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		var failure struct {
			RetrySafe bool   `json:"retrySafe"`
			Code      string `json:"code"`
		}
		// Read only the server's retry decision. Provider messages can contain
		// credentials or signed links and must not reach terminal output.
		errorData, readErr := io.ReadAll(io.LimitReader(response.Body, 65537))
		if readErr != nil || len(errorData) > 65536 || json.Unmarshal(errorData, &failure) != nil {
			failure.RetrySafe = false
			failure.Code = ""
		}
		if source, _ := body["source"].(string); !usesNativeImageFormat(source) {
			failure.RetrySafe = false
			failure.Code = ""
		}
		return result, &imageGenerationError{status: response.StatusCode, retrySafe: failure.RetrySafe, code: failure.Code}
	}
	data, err = io.ReadAll(io.LimitReader(response.Body, 65537))
	if err != nil || len(data) > 65536 || json.Unmarshal(data, &result) != nil || result.Image == "" {
		return result, &imageGenerationError{}
	}
	return result, nil
}

func (c *accountClient) generateImage(ctx context.Context, opts imageOptions) error {
	credentials, err := c.store.Load()
	if err != nil {
		return err
	}
	if !credentials.valid() {
		return errors.New("you are not signed in; run glowbom login first")
	}
	output, err := prepareImageOutput(opts.Output)
	if err != nil {
		return err
	}
	defer output.Close()
	body, err := prepareImageRequest(ctx, c.http, opts)
	if err != nil {
		return err
	}
	refreshed := credentials.ExpiresAt <= time.Now().Add(time.Minute).Unix()
	if refreshed {
		credentials, err = c.refresh(ctx, credentials)
		if err != nil {
			return err
		}
	}
	if err := ctx.Err(); err != nil {
		return errors.New("image generation canceled before sending the request")
	}
	if opts.RequestID != "" {
		cost := elevenLabsImageAllowanceUSD
		fmt.Fprintln(c.out, "Checking saved image request and its original charge.")
		fmt.Fprintf(c.out, "If this request never reached Glowbom, it can start its first generation for %s Glowbom credits ($%.4f allowance).\n", formatCredits(creditsFromUSD(&cost)), cost)
		fmt.Fprintf(c.out, "Request ID: %s\n", opts.RequestID)
	} else {
		if usesNativeImageFormat(opts.Source) {
			cost := elevenLabsImageAllowanceUSD
			label := "Generation price"
			if opts.Source == grokImageSource {
				cost = 0.048 + float64(len(opts.References))*0.012
				label = "Maximum generation price"
			}
			fmt.Fprintf(c.out, "%s: %s Glowbom credits ($%.4f allowance), including selected references.\n", label, formatCredits(creditsFromUSD(&cost)), cost)
		}
		fmt.Fprintln(c.out, "Generating image...")
	}
	result, err := c.requestImage(ctx, credentials.IDToken, body)
	var failure *imageGenerationError
	// This API verifies authentication before reserving allowance or generating.
	if !refreshed && errors.As(err, &failure) && failure.status == http.StatusUnauthorized {
		credentials, err = c.refresh(ctx, credentials)
		if err == nil {
			result, err = c.requestImage(ctx, credentials.IDToken, body)
		}
	}
	if err != nil {
		if opts.RequestID != "" && errors.As(err, &failure) && !failure.retrySafe &&
			(failure.status == 0 || failure.status == http.StatusAccepted || failure.status >= 500) &&
			failure.code != "image_request_unconfirmed" && failure.code != "image_result_not_saved" && failure.code != "image_request_released" {
			return imageResumeError(err, opts.RequestID)
		}
		return err
	}
	if cost := result.Usage.Cost; result.Usage.Status == "settled" && cost != nil && *cost >= 0 && !math.IsNaN(*cost) && !math.IsInf(*cost, 0) {
		fmt.Fprintf(c.out, "Generation cost: %s Glowbom credits\n", formatCredits(creditsFromUSD(cost)))
	} else {
		fmt.Fprintln(c.out, "Generation cost is pending confirmation; check glowbom account for your remaining allowance.")
	}
	path, err := output.Save(ctx, c.http, result.Image)
	if err != nil {
		failure := fmt.Errorf("image generated, but saving failed: %w. Generation was not retried", err)
		if opts.RequestID != "" {
			return imageResumeError(failure, opts.RequestID)
		}
		return failure
	}
	fmt.Fprintf(c.out, "Saved image: %s\n", path)
	return nil
}

func runImageCommand(args []string) int {
	opts, err := parseImageOptions(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Print(imageUsage)
		return 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Glowbom:", err)
		fmt.Fprint(os.Stderr, imageUsage)
		return 2
	}
	c, err := newAccountClient()
	if err == nil {
		ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
		defer cancel()
		err = c.generateImage(ctx, opts)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "Glowbom:", err)
		return 1
	}
	return 0
}
