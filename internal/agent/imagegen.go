package agent

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/agent/tools"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/config"
	"github.com/Omerfaruk-aydn/Atlas-Agent/internal/credentials"
	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	antigravityoauth "github.com/Omerfaruk-aydn/Atlas-Agent/internal/oauth/antigravity"
)

const (
	imageTimeout = 4 * time.Minute
	// The Codex backend only serves its own model names; the image tool runs
	// inside a normal turn of this model.
	chatGPTImageHost = "gpt-6.1-sol"
	// Antigravity's Cloud Code backend serves this image model to Google AI
	// accounts (checked 2026-11-13 on a g1-pro-tier login).
	antigravityImageModel = "gemini-3.1-flash-image"
	maxSSELine            = 64 << 20
)

// Image providers, in the order they are tried.
const (
	imageProviderChatGPT     = "chatgpt"
	imageProviderAntigravity = "antigravity"
	// imageProviderGrok is the SuperGrok / X Premium sign-in.
	imageProviderGrok = "grok-web"
)

// imageQuotaModel is the model name image cooldowns are recorded under, so
// an account whose image quota is used up still serves chat, and the other
// way round only when the provider blocks the whole account.
const imageQuotaModel = "image-generation"

// imageProviders lists the providers to try. only, or the
// ATLAS_IMAGE_PROVIDER environment variable, pins one.
func imageProviders(only string) []string {
	if only == "" || only == "auto" {
		only = strings.ToLower(strings.TrimSpace(os.Getenv("ATLAS_IMAGE_PROVIDER")))
	}
	switch only {
	case "", "auto":
	case "grok", "supergrok", imageProviderGrok:
		return []string{imageProviderGrok}
	default:
		return []string{only}
	}
	return []string{imageProviderChatGPT, imageProviderAntigravity, imageProviderGrok}
}

// imageMakerFunc makes one picture with one signed-in account.
type imageMakerFunc func(ctx context.Context, cfg config.ProviderConfig, prompt, aspect string) ([]byte, string, error)

// imageGenerator is the design canvas's picture maker; see makeImage.
func (c *coordinator) imageGenerator() tools.ImageGenerator {
	return func(ctx context.Context, prompt, aspect string) ([]byte, string, error) {
		res, err := c.makeImage(ctx, prompt, aspect, "")
		return res.Data, res.Mime, err
	}
}

// imageMaker is image_generate's picture maker; see makeImage.
func (c *coordinator) imageMaker() tools.ImageMaker {
	return c.makeImage
}

// makeImage makes a picture with the subscriptions the person is signed in
// to, so no image API key is needed. ChatGPT goes first, then Antigravity,
// then Grok.
// Every signed-in account of a provider is tried in order: an account whose
// image quota is used up, that is rate-limited or whose plan has no image
// model waits in the shared account tracker and the next one is asked at
// once. An error every account would give (a refused prompt, a bad request)
// moves on to the next provider instead.
func (c *coordinator) makeImage(ctx context.Context, prompt, aspect, only string) (tools.ImageResult, error) {
	ctx, cancel := context.WithTimeout(ctx, imageTimeout)
	defer cancel()
	tracker := accountTrackerFor(c.cfg.Config().Options.DataDirectory)
	var errs []string
	for _, id := range imageProviders(only) {
		var draw imageMakerFunc
		switch id {
		case imageProviderChatGPT:
			draw = chatGPTImage
		case imageProviderAntigravity:
			draw = antigravityImage
		case imageProviderGrok:
			draw = grokImage
		default:
			errs = append(errs, id+": not an image provider (use chatgpt, antigravity or grok)")
			continue
		}
		res, err := c.imageFromAccounts(ctx, tracker, id, draw, prompt, aspect)
		if err == nil {
			return res, nil
		}
		if ctx.Err() != nil {
			return tools.ImageResult{}, ctx.Err()
		}
		errs = append(errs, id+": "+err.Error())
	}
	return tools.ImageResult{}, errors.New(strings.Join(errs, "; "))
}

// imageFromAccounts tries each signed-in account of provider id in turn.
func (c *coordinator) imageFromAccounts(ctx context.Context, tracker *credentials.Accounts, id string, draw imageMakerFunc, prompt, aspect string) (tools.ImageResult, error) {
	pc, ok := c.cfg.Config().Providers.Get(id)
	if !ok || pc.Disable {
		return tools.ImageResult{}, errors.New("not signed in")
	}
	var accounts []config.Credential
	for _, cred := range pc.Credentials() {
		if cred.OAuthToken != nil && cred.OAuthToken.AccessToken != "" {
			accounts = append(accounts, cred)
		}
	}
	if len(accounts) == 0 {
		return tools.ImageResult{}, errors.New("not signed in")
	}
	var waits []string
	for _, cred := range accounts {
		name := accountName(cred)
		if cd, blocked := tracker.Blocked(id, cred.Slot, imageQuotaModel); blocked {
			waits = append(waits, fmt.Sprintf("%s waits until %s (%s)", name, cd.Until.Local().Format("15:04"), cd.Reason))
			continue
		}
		cred, err := c.freshAccount(ctx, id, cred)
		if err != nil {
			tracker.Block(id, cred.Slot, credentials.Cooldown{Reason: credentials.ReasonAuth, Until: time.Now().Add(defaultAuthCooldown), Model: imageQuotaModel})
			waits = append(waits, name+": sign-in expired ("+err.Error()+")")
			continue
		}
		data, mime, err := draw(ctx, pc.ForCredential(cred), prompt, aspect)
		kind := failureOther
		if err != nil {
			kind = classifyAccountFailure(err)
		}
		if kind == failureAuth {
			// A token rejected before its expiry: renew it once.
			if fresh, rerr := c.renewAccount(ctx, id, cred.Slot); rerr == nil {
				cred = fresh
				data, mime, err = draw(ctx, pc.ForCredential(cred), prompt, aspect)
				kind = failureOther
				if err != nil {
					kind = classifyAccountFailure(err)
				}
			}
		}
		if err == nil {
			return tools.ImageResult{Data: data, Mime: mime, Provider: pc.Name, Account: name, Plan: cred.Plan}, nil
		}
		if kind == failureOther || ctx.Err() != nil {
			// Every account would answer the same; the next provider may not.
			if len(waits) > 0 {
				return tools.ImageResult{}, fmt.Errorf("%w (%s)", err, strings.Join(waits, "; "))
			}
			return tools.ImageResult{}, err
		}
		cd := accountCooldown(kind, err, time.Now())
		cd.Model = imageQuotaModel
		tracker.Block(id, cred.Slot, cd)
		slog.Info("Image account unavailable, trying the next account", "provider", id, "account", name, "reason", cd.Reason, "until", cd.Until.Format(time.RFC3339))
		waits = append(waits, fmt.Sprintf("%s: %s until %s", name, cd.Reason, cd.Until.Local().Format("15:04")))
	}
	return tools.ImageResult{}, errors.New("no account can make images now: " + strings.Join(waits, "; "))
}

// accountName is how an account is named in results: its label (usually
// the email) and plan, or its slot.
func accountName(cred config.Credential) string {
	name := cmp.Or(cred.Label, cred.Slot)
	if cred.Plan != "" {
		name += " (" + cred.Plan + ")"
	}
	return name
}

// freshAccount returns cred with a usable access token, renewing an
// expired one first.
func (c *coordinator) freshAccount(ctx context.Context, providerID string, cred config.Credential) (config.Credential, error) {
	if cred.OAuthToken == nil || !cred.OAuthToken.IsExpired() {
		return cred, nil
	}
	return c.renewAccount(ctx, providerID, cred.Slot)
}

// renewAccount refreshes one account's token and returns it as stored.
func (c *coordinator) renewAccount(ctx context.Context, providerID, slot string) (config.Credential, error) {
	return c.refreshAccount(providerID)(ctx, slot)
}

// imageHTTPError turns a failed image response into a ProviderError, so
// quota, rate-limit and plan answers are recognised like a chat model's.
func imageHTTPError(resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	headers := make(map[string]string, len(resp.Header))
	for k := range resp.Header {
		headers[strings.ToLower(k)] = resp.Header.Get(k)
	}
	msg := strings.TrimSpace(string(body))
	return &fantasy.ProviderError{
		Title:           fantasy.ErrorTitleForStatusCode(resp.StatusCode),
		Message:         fmt.Sprintf("status %d: %s", resp.StatusCode, msg),
		StatusCode:      resp.StatusCode,
		ResponseBody:    body,
		ResponseHeaders: headers,
	}
}

func chatGPTImage(ctx context.Context, cfg config.ProviderConfig, prompt, aspect string) ([]byte, string, error) {
	size := "1024x1024"
	switch aspect {
	case "3:4", "9:16":
		size = "1024x1536"
	case "4:3", "16:9":
		size = "1536x1024"
	}
	opts := tools.ImageRequestFrom(ctx)
	instructions := "You make pictures. Call the image_generation tool once with the user's description. Add no text to the picture."
	if opts.Text {
		instructions = "You make pictures. Call the image_generation tool once with the user's description. Render every quoted text exactly as written, spelled correctly and legible; add no other text."
	}
	if opts.Designer {
		instructions = "You are a senior product designer making one app screen. If the subject is a real event, place or product, search the web first to get the facts right, and think about how the best real apps in this category look. Then call the image_generation tool once. Draw the screen the way a shipped App Store app looks: native components, one job per screen, generous space. Render every quoted text exactly as written, spelled correctly and legible; add no other text."
	}
	content := []any{map[string]any{"type": "input_text", "text": prompt}}
	for _, r := range opts.References {
		content = append(content, map[string]any{"type": "input_image", "image_url": "data:" + cmpMime(r.Mime) + ";base64," + base64.StdEncoding.EncodeToString(r.Data)})
	}
	quality := "medium"
	if opts.Quality != "" {
		quality = opts.Quality
	}
	toolList := []any{map[string]any{"type": "image_generation", "size": size, "quality": quality}}
	if opts.Designer {
		toolList = append([]any{map[string]any{"type": "web_search"}}, toolList...)
	}
	build := func(tl []any) ([]byte, error) {
		return json.Marshal(map[string]any{
			"model":        chatGPTImageHost,
			"instructions": instructions,
			"input": []any{map[string]any{
				"type": "message", "role": "user",
				"content": content,
			}},
			"tools":       tl,
			"tool_choice": "auto",
			"stream":      true,
			"store":       false,
		})
	}
	body, err := build(toolList)
	if err != nil {
		return nil, "", err
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://chatgpt.com/backend-api/codex"
	}
	send := func(payload []byte) (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/responses", bytes.NewReader(payload))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "text/event-stream")
		req.Header.Set("Authorization", "Bearer "+cfg.OAuthToken.AccessToken)
		req.Header.Set("originator", "codex_cli_rs")
		if cfg.OAuthToken.AccountID != "" {
			req.Header.Set("chatgpt-account-id", cfg.OAuthToken.AccountID)
		}
		return http.DefaultClient.Do(req)
	}
	resp, err := send(body)
	if err != nil {
		return nil, "", err
	}
	if resp.StatusCode == http.StatusBadRequest && opts.Designer {
		// A backend that refuses web search still paints.
		resp.Body.Close()
		if body, err = build(toolList[len(toolList)-1:]); err != nil {
			return nil, "", err
		}
		if resp, err = send(body); err != nil {
			return nil, "", err
		}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", imageHTTPError(resp)
	}

	var said strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 1<<20), maxSSELine)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ev struct {
			Type  string `json:"type"`
			Delta string `json:"delta"`
			Item  struct {
				Type   string `json:"type"`
				Result string `json:"result"`
			} `json:"item"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &ev) != nil {
			continue
		}
		switch {
		case ev.Type == "response.output_item.done" && ev.Item.Type == "image_generation_call" && ev.Item.Result != "":
			img, err := base64.StdEncoding.DecodeString(ev.Item.Result)
			if err != nil {
				return nil, "", fmt.Errorf("decode image: %w", err)
			}
			return img, "image/png", nil
		case ev.Type == "response.output_text.delta":
			said.WriteString(ev.Delta)
		}
	}
	if err := sc.Err(); err != nil {
		return nil, "", err
	}
	if said.Len() > 0 {
		return nil, "", fmt.Errorf("no image came back; the model said: %s", strings.TrimSpace(said.String()))
	}
	return nil, "", errors.New("no image came back")
}

func antigravityImage(ctx context.Context, cfg config.ProviderConfig, prompt, aspect string) ([]byte, string, error) {
	project := cfg.ExtraParams["project"]
	if project == "" {
		project = cfg.OAuthToken.AccountID
	}
	if project == "" {
		return nil, "", errors.New("the login has no Cloud project; sign in again")
	}
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" || base == "https://cloudcode-pa.googleapis.com" {
		base = "https://daily-cloudcode-pa.googleapis.com"
	}
	opts := tools.ImageRequestFrom(ctx)
	lead := "Generate an image, with no text in it: "
	if opts.Text {
		lead = "Generate an image. Render every quoted text exactly as written, spelled correctly and legible; add no other text. "
	}
	parts := []any{map[string]any{"text": lead + prompt}}
	for _, r := range opts.References {
		parts = append(parts, map[string]any{"inlineData": map[string]any{"mimeType": cmpMime(r.Mime), "data": base64.StdEncoding.EncodeToString(r.Data)}})
	}
	gen := map[string]any{"responseModalities": []string{"TEXT", "IMAGE"}}
	if aspect != "" && aspect != "1:1" {
		gen["imageConfig"] = map[string]any{"aspectRatio": aspect}
	}
	body, err := json.Marshal(map[string]any{
		"project":     project,
		"model":       antigravityImageModel,
		"userAgent":   "antigravity",
		"requestId":   "agent-" + uuid.NewString(),
		"requestType": "agent",
		"request": map[string]any{
			"contents":         []any{map[string]any{"role": "user", "parts": parts}},
			"generationConfig": gen,
		},
	})
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1internal:streamGenerateContent?alt=sse", bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+cfg.OAuthToken.AccessToken)
	for k, v := range antigravityoauth.RequestHeaders() {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", imageHTTPError(resp)
	}

	var said strings.Builder
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 0, 1<<20), maxSSELine)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var ev struct {
			Response *struct {
				Candidates []struct {
					Content struct {
						Parts []struct {
							Text       string `json:"text"`
							InlineData *struct {
								MimeType string `json:"mimeType"`
								Data     string `json:"data"`
							} `json:"inlineData"`
						} `json:"parts"`
					} `json:"content"`
				} `json:"candidates"`
			} `json:"response"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(line[5:])), &ev) != nil || ev.Response == nil {
			continue
		}
		for _, cand := range ev.Response.Candidates {
			for _, part := range cand.Content.Parts {
				if part.InlineData != nil && part.InlineData.Data != "" {
					img, err := base64.StdEncoding.DecodeString(part.InlineData.Data)
					if err != nil {
						return nil, "", fmt.Errorf("decode image: %w", err)
					}
					return img, cmpMime(part.InlineData.MimeType), nil
				}
				said.WriteString(part.Text)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, "", err
	}
	if said.Len() > 0 {
		return nil, "", fmt.Errorf("no image came back; the model said: %s", strings.TrimSpace(said.String()))
	}
	return nil, "", errors.New("no image came back")
}

// grokImageModels are xAI's Grok Imagine models, best first. Which of
// them a subscription may call depends on the account and xAI's rollout,
// so a model the account does not have moves on to the next one.
var grokImageModels = []string{"grok-imagine-image-quality", "grok-imagine-image-2.0", "grok-imagine-image"}

// grokImage makes a picture with xAI's image API, signed in with a SuperGrok
// or X Premium subscription. A reference picture turns the call into an
// edit of that picture; the API takes one source image.
func grokImage(ctx context.Context, cfg config.ProviderConfig, prompt, aspect string) ([]byte, string, error) {
	base := strings.TrimRight(cfg.BaseURL, "/")
	if base == "" {
		base = "https://api.x.ai/v1"
	}
	opts := tools.ImageRequestFrom(ctx)
	if opts.Text {
		prompt += "\n\nRender every quoted text exactly as written, spelled correctly and legible; add no other text."
	} else {
		prompt += "\n\nAdd no text, lettering or watermark to the picture."
	}
	resolution := "1k"
	if opts.Quality == "high" {
		resolution = "2k"
	}
	endpoint := "/images/generations"
	var source map[string]any
	if len(opts.References) > 0 {
		r := opts.References[0]
		endpoint = "/images/edits"
		source = map[string]any{"type": "image_url", "url": "data:" + cmpMime(r.Mime) + ";base64," + base64.StdEncoding.EncodeToString(r.Data)}
	}
	var lastErr error
	for _, model := range grokImageModels {
		req := map[string]any{
			"model":           model,
			"prompt":          prompt,
			"n":               1,
			"resolution":      resolution,
			"response_format": "b64_json",
		}
		if aspect != "" {
			req["aspect_ratio"] = aspect
		}
		if source != nil {
			req["image"] = source
		}
		data, mime, err := grokImageCall(ctx, cfg, base+endpoint, req)
		if err == nil {
			return data, mime, nil
		}
		lastErr = err
		if !grokModelMissing(err) {
			return nil, "", err
		}
	}
	return nil, "", lastErr
}

func grokImageCall(ctx context.Context, cfg config.ProviderConfig, url string, payload map[string]any) ([]byte, string, error) {
	body, err := json.Marshal(payload)
	if err != nil {
		return nil, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return nil, "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.OAuthToken.AccessToken)
	for k, v := range cfg.ExtraHeaders {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, "", imageHTTPError(resp)
	}
	var out struct {
		Data []struct {
			B64JSON       string `json:"b64_json"`
			RevisedPrompt string `json:"revised_prompt"`
		} `json:"data"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxSSELine)).Decode(&out); err != nil {
		return nil, "", fmt.Errorf("decode response: %w", err)
	}
	if len(out.Data) == 0 || out.Data[0].B64JSON == "" {
		return nil, "", errors.New("no image came back")
	}
	img, err := base64.StdEncoding.DecodeString(out.Data[0].B64JSON)
	if err != nil {
		return nil, "", fmt.Errorf("decode image: %w", err)
	}
	return img, http.DetectContentType(img), nil
}

// grokModelMissing reports an answer that names the model as unknown or not
// available to the account, as opposed to quota or a refused prompt.
func grokModelMissing(err error) bool {
	var pe *fantasy.ProviderError
	if !errors.As(err, &pe) || (pe.StatusCode != http.StatusBadRequest && pe.StatusCode != http.StatusNotFound && pe.StatusCode != http.StatusForbidden) {
		return false
	}
	text := strings.ToLower(pe.Message)
	return strings.Contains(text, "model") && !mentionsQuota(text) &&
		(strings.Contains(text, "not found") || strings.Contains(text, "does not exist") || strings.Contains(text, "not available") ||
			strings.Contains(text, "not supported") || strings.Contains(text, "unknown") || strings.Contains(text, "invalid model") || strings.Contains(text, "no access") || strings.Contains(text, "does not have access"))
}

func cmpMime(m string) string {
	if m == "" {
		return "image/png"
	}
	return m
}
