// Package render turns HTML, Markdown, or Go templates into images using the
// rendering service configured in Core.
//
// [Image] reads the current service settings through the active component Session
// and sends the render request directly to the service. [Available] checks
// restricted rendering support without rendering a document. Use [Request] to select
// the input and [Options] to control the output.
package render

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/url"

	"github.com/AlonaBot/AlonaBot/sdk/errcode"
	"github.com/AlonaBot/AlonaBot/sdk/internal/registry"
	"github.com/AlonaBot/htmlrender"
	"github.com/AlonaBot/htmlrender/client"
)

// Request selects a document, its resources, and the rendering options.
type Request struct {
	HTML       string
	Markdown   string
	Template   interface{ Execute(io.Writer, any) error }
	Data       any   // Passed to Template.Execute.
	Assets     fs.FS // Relative asset URLs resolve from this filesystem's root.
	BaseURL    string
	Engine     EngineName // Empty uses the service's default engine.
	Restricted bool       // Disable scripts and external resources; requires Chromium and forbids Assets and BaseURL.
	Options    Options
}

// Options controls viewport, clipping, encoding, and resource loading. The
// defaults are an 800 × 720 CSS pixel viewport, scale 1, full-page PNG, no
// selector or clip, JPEG quality 90, opaque background, and 10 seconds for
// resources. ResourceTimeout uses whole milliseconds and bounds resource loading
// on the service. Selector captures the first matching element and excludes Clip.
// JPEGQuality ranges from 1 to 100.
type Options = htmlrender.Options

// Rect describes a clip rectangle in CSS pixels.
type Rect = htmlrender.Rect

// EngineName identifies a rendering engine registered on the service.
type EngineName = htmlrender.EngineName

// Format identifies the output image encoding.
type Format = htmlrender.Format

const (
	// Blitz selects the static HTML and CSS renderer.
	Blitz = htmlrender.Blitz
	// Chromium selects the browser renderer.
	Chromium = htmlrender.Chromium
	// PNG selects PNG output.
	PNG = htmlrender.PNG
	// JPEG selects JPEG output.
	JPEG = htmlrender.JPEG
)

// Result contains image bytes and the metadata returned by the rendering service.
type Result = htmlrender.Result

// Status reports whether the rendering service accepts model content.
type Status int

const (
	// Ready indicates the service is enabled, configured and supports restricted rendering.
	Ready Status = iota + 1
	// Disabled indicates the administrator turned rendering off.
	Disabled
	// Unconfigured indicates rendering is enabled without a usable endpoint.
	Unconfigured
	// RestrictedUnsupported indicates the backend lacks restricted rendering.
	RestrictedUnsupported
)

// HTTPError exposes the rendering service's HTTP status and complete response body.
type HTTPError = client.HTTPError

// Image renders a document through the current component Session.
//
// Render an HTML snippet with the service defaults.
//
//	img, err := render.Image(ctx, render.Request{HTML: "<p>Export complete.</p>"})
//	if err != nil {
//		return err
//	}
//	return saveImage(img.ImageBytes)
//
// Render a Markdown report and request JPEG output.
//
//	img, err := render.Image(ctx, render.Request{
//		Markdown: report, Options: render.Options{Format: render.JPEG},
//	})
//	if err != nil {
//		return err
//	}
//	return saveImage(img.ImageBytes)
//
// Specify exactly one of HTML, Markdown, and Template, and at most one of
// Assets and BaseURL. Only Template accepts Data. Other combinations return
// [errcode.InvalidArgument]. Use html/template for contextual escaping of user
// input; text/template does not escape it.
// Templates run locally and return execution errors directly. Use relative URLs
// for CSS and images in Assets instead of embedding base64 in the HTML. Put
// remote image URLs in the document and install Chinese fonts on the rendering
// service, which loads the resources and produces the image. Recent Chromium
// versions block pages from loading loopback and LAN addresses, so put such
// images in Assets.
//
// Pass an active handler context or a context scoped to an activated component
// such as OnActivated, as with media.Upload. Use Core v0.6.0 or a development
// build that provides core.render.settings; an older Core returns
// [errcode.NotFound]. Calls from OnStart, OnReady, OnSleep, or OnStop, another
// inactive Session, an empty endpoint or a disabled rendering service return
// [errcode.FailedPrecondition], as does HTTP 401. plugintest starts with an
// empty endpoint. In-process components select their Session through ctx.
// Unreachable services return [errcode.Unavailable]. HTTP 400 returns
// [errcode.InvalidArgument]; other unsuccessful statuses return
// [errcode.Internal]. Retrieve the original [HTTPError] with errors.As.
// Cancellation returns [errcode.Cancelled] and an expired deadline returns
// [errcode.DeadlineExceeded]; the original context error remains available
// through errors.Is. The render also ends when the component Session closes.
// HTTP connections are reused while the endpoint and token stay the same.
// Creating a rendering client requires a non-nil *http.Transport as
// http.DefaultTransport and otherwise returns [errcode.FailedPrecondition].
//
// Set Restricted to render model-generated content. Restricted requests must
// choose Chromium explicitly and omit Assets and BaseURL; other combinations
// return [errcode.InvalidArgument]. Backends that lack restricted rendering
// cause [Image] to return [errcode.FailedPrecondition] before sending the document.
func Image(ctx context.Context, request Request) (Result, error) {
	// 1. Validate the document source before using the active Session.
	if err := request.validate(); err != nil {
		return Result{}, err
	}
	session, err := registry.WireSession(ctx)
	if err != nil {
		return Result{}, err
	}
	if err := ctx.Err(); err != nil {
		return Result{}, contextFailure(err, nil)
	}

	// 2. Execute the template and read the caller's assets locally.
	input, err := request.prepare()
	if err != nil {
		return Result{}, err
	}

	// 3. Refresh service settings, then render directly on the selected client.
	cache := sessionClients(session)
	renderer, err := cache.acquire(ctx, session)
	if err != nil {
		return Result{}, err
	}
	defer renderer.release()

	renderContext, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(cache.lifetime, cancel)
	defer stop()

	if request.Restricted {
		supported, err := supportsRestricted(renderContext, renderer.config.Endpoint)
		if err != nil {
			return Result{}, err
		}
		if !supported {
			return Result{}, errcode.FailedPrecondition.New("render service does not support restricted rendering")
		}
	}
	result, err := renderer.client.Render(renderContext, input)
	return result, renderFailure(renderContext, err)
}

// Available reports whether the rendering service can accept model content.
//
//	status, err := render.Available(ctx)
//	if err != nil {
//		return err
//	}
//	if status != render.Ready {
//		return unavailable(status)
//	}
//
// It returns [Disabled] when the administrator turned rendering off,
// [Unconfigured] when rendering is enabled without an endpoint,
// [RestrictedUnsupported] when the service lacks restricted rendering, and
// [Ready] when all checks pass. Use the same context rules as [Image]: an
// inactive Session returns [errcode.FailedPrecondition], an older Core without
// core.render.settings returns [errcode.NotFound], and cancellation returns
// [errcode.Cancelled] or [errcode.DeadlineExceeded]. An unreachable service or
// an unsuccessful health response returns a classified error, which reports a
// query failure rather than a rendering capability state.
func Available(ctx context.Context) (Status, error) {
	session, err := registry.WireSession(ctx)
	if err != nil {
		return 0, err
	}
	if err := ctx.Err(); err != nil {
		return 0, contextFailure(err, nil)
	}

	settings, err := fetchSettings(ctx, session)
	if err != nil {
		return 0, err
	}
	if !settings.enabled {
		return Disabled, nil
	}
	if settings.endpoint == "" {
		return Unconfigured, nil
	}

	healthContext, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(sessionClients(session).lifetime, cancel)
	defer stop()
	supported, err := supportsRestricted(healthContext, settings.endpoint)
	if err != nil {
		return 0, err
	}
	if !supported {
		return RestrictedUnsupported, nil
	}
	return Ready, nil
}

// validate checks the document sources and resources before invoking caller code.
func (r Request) validate() error {
	var sources int
	if r.HTML != "" {
		sources++
	}
	if r.Markdown != "" {
		sources++
	}
	if r.Template != nil {
		sources++
	}
	if sources != 1 {
		return errcode.InvalidArgument.New("provide exactly one of html, markdown or template")
	}
	if r.Assets != nil && r.BaseURL != "" {
		return errcode.InvalidArgument.New("choose assets or base_url")
	}
	if r.Template == nil && r.Data != nil {
		return errcode.InvalidArgument.New("data requires a template")
	}
	if r.Restricted {
		if r.Engine != Chromium {
			return errcode.InvalidArgument.New("restricted rendering requires the chromium engine")
		}
		if r.Assets != nil || r.BaseURL != "" {
			return errcode.InvalidArgument.New("restricted rendering forbids assets and base_url")
		}
	}
	return nil
}

// prepare executes a template and reads the assets to send to the renderer.
func (r Request) prepare() (htmlrender.Request, error) {
	input := htmlrender.Request{HTML: r.HTML, Markdown: r.Markdown, BaseURL: r.BaseURL, Engine: r.Engine, Restricted: r.Restricted, Options: r.Options}
	if r.Template != nil {
		var output bytes.Buffer
		if err := r.Template.Execute(&output, r.Data); err != nil {
			return htmlrender.Request{}, err
		}
		input.HTML = output.String()
	}

	if r.Assets != nil {
		assets, err := htmlrender.AssetsFromFS(r.Assets)
		if err != nil {
			return htmlrender.Request{}, fmt.Errorf("read render assets: %w", err)
		}
		input.Assets = assets
	}
	return input, nil
}

// renderFailure classifies client failures while preserving the underlying error.
func renderFailure(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if cause := ctx.Err(); cause != nil {
		return contextFailure(cause, err)
	}

	var response *HTTPError
	if errors.As(err, &response) {
		switch response.StatusCode {
		case http.StatusBadRequest:
			return fmt.Errorf("%w: %w", errcode.InvalidArgument.New("renderer rejected the request"), err)
		case http.StatusUnauthorized:
			return fmt.Errorf("%w: %w", errcode.FailedPrecondition.New("check render.token in core_config.json or WebUI"), err)
		default:
			return fmt.Errorf("%w: %w", errcode.Internal.New("renderer returned an error response"), err)
		}
	}

	var transport *url.Error
	var marshal *json.MarshalerError
	var value *json.UnsupportedValueError
	switch {
	case errors.As(err, &transport):
		return fmt.Errorf("%w: %w", errcode.Unavailable.New("could not reach the rendering service"), err)
	case errors.As(err, &marshal), errors.As(err, &value):
		return fmt.Errorf("%w: %w", errcode.InvalidArgument.New("encode render request"), err)
	default:
		return fmt.Errorf("%w: %w", errcode.Internal.New("read render response"), err)
	}
}

// contextFailure exposes the SDK error code and the caller's context cause.
func contextFailure(cause, err error) error {
	code := errcode.Cancelled
	if errors.Is(cause, context.DeadlineExceeded) {
		code = errcode.DeadlineExceeded
	}
	public := code.New(cause.Error())
	if errors.Is(err, cause) {
		return errors.Join(public, err)
	}
	return errors.Join(public, cause, err)
}
