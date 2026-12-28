package commandcode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	fantasy "github.com/Omerfaruk-aydn/Atlas-Agent/internal/deps/atlas-llm"
	"github.com/stretchr/testify/require"
)

func TestGenerateWireAndStream(t *testing.T) {
	t.Parallel()

	var gotBody map[string]any
	var gotHeaders http.Header

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		require.Equal(t, "/v1/generate", r.URL.Path)
		gotHeaders = r.Header.Clone()
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))

		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		lines := []string{
			`{"type":"start"}`,
			`{"type":"reasoning-delta","id":"r0","text":"think "}`,
			`{"type":"text-delta","id":"t0","text":"OK"}`,
			`{"type":"tool-call","toolCallId":"call_1","toolName":"bash","input":{"command":"ls"}}`,
			`{"type":"finish","finishReason":"tool-calls","totalUsage":{"inputTokens":10,"outputTokens":5,"totalTokens":15,"reasoningTokens":2,"cachedInputTokens":0}}`,
		}
		for _, line := range lines {
			fmt.Fprintln(w, line)
			if flusher != nil {
				flusher.Flush()
			}
		}
	}))
	defer srv.Close()

	p, err := New(WithAccessToken("test-key"), WithBaseURL(srv.URL), WithReasoningEffort("high"))
	require.NoError(t, err)
	lm, err := p.LanguageModel(context.Background(), "stealth/glyph-cluster:free")
	require.NoError(t, err)

	resp, err := lm.Generate(context.Background(), fantasy.Call{
		Prompt: fantasy.Prompt{
			fantasy.NewSystemMessage("system prompt"),
			fantasy.NewUserMessage("hello"),
		},
		Tools: []fantasy.Tool{fantasy.FunctionTool{
			Name:        "bash",
			Description: "run a command",
			InputSchema: map[string]any{"type": "object"},
		}},
	})
	require.NoError(t, err)

	require.Equal(t, "OK", resp.Content.Text())
	require.Contains(t, resp.Content.ReasoningText(), "think")
	require.Equal(t, fantasy.FinishReasonToolCalls, resp.FinishReason)
	require.EqualValues(t, 15, resp.Usage.TotalTokens)
	require.EqualValues(t, 2, resp.Usage.ReasoningTokens)

	toolCalls := resp.Content.ToolCalls()
	require.Len(t, toolCalls, 1)
	require.Equal(t, "call_1", toolCalls[0].ToolCallID)
	require.Equal(t, "bash", toolCalls[0].ToolName)
	require.JSONEq(t, `{"command":"ls"}`, toolCalls[0].Input)

	// Required identity headers.
	require.Equal(t, "Bearer test-key", gotHeaders.Get("Authorization"))
	require.Equal(t, "cli", gotHeaders.Get("User-Agent"))
	require.Equal(t, "production", gotHeaders.Get("x-cli-environment"))
	require.NotEmpty(t, gotHeaders.Get("x-command-code-version"))

	// Body shape: config + mode + params(required fields).
	require.Equal(t, "agent", gotBody["mode"])
	require.Equal(t, "default", gotBody["permissionMode"])
	cfg, ok := gotBody["config"].(map[string]any)
	require.True(t, ok)
	require.Contains(t, cfg, "workingDir")
	require.Contains(t, cfg, "isGitRepo")

	params, ok := gotBody["params"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "stealth/glyph-cluster:free", params["model"])
	require.Equal(t, "system prompt", params["system"])
	require.Equal(t, true, params["stream"])
	require.Equal(t, "high", params["reasoning_effort"])
	require.NotNil(t, params["messages"])
	require.NotNil(t, params["tools"])
}

func TestStreamParts(t *testing.T) {
	t.Parallel()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `{"type":"text-delta","id":"t0","text":"hi"}`)
		fmt.Fprintln(w, `{"type":"finish","finishReason":"stop","totalUsage":{"totalTokens":3}}`)
	}))
	defer srv.Close()

	p, err := New(WithAccessToken("k"), WithBaseURL(srv.URL))
	require.NoError(t, err)
	lm, err := p.LanguageModel(context.Background(), "m")
	require.NoError(t, err)

	seq, err := lm.Stream(context.Background(), fantasy.Call{Prompt: fantasy.Prompt{fantasy.NewUserMessage("hi")}})
	require.NoError(t, err)

	var text string
	var finish fantasy.FinishReason
	var usage fantasy.Usage
	for part := range seq {
		switch part.Type {
		case fantasy.StreamPartTypeTextDelta:
			text += part.Delta
		case fantasy.StreamPartTypeFinish:
			finish = part.FinishReason
			usage = part.Usage
		}
	}
	require.Equal(t, "hi", text)
	require.Equal(t, fantasy.FinishReasonStop, finish)
	require.EqualValues(t, 3, usage.TotalTokens)
}

func TestBuildBodyClampsMaxTokens(t *testing.T) {
	t.Parallel()

	p, err := New(WithAccessToken("k"))
	require.NoError(t, err)
	lmAny, err := p.LanguageModel(context.Background(), "deepseek/deepseek-v4.1-flash")
	require.NoError(t, err)
	lm := lmAny.(*languageModel)
	prompt := fantasy.Prompt{fantasy.NewUserMessage("hi")}

	huge := int64(384000)
	body := lm.buildBody(fantasy.Call{Prompt: prompt, MaxOutputTokens: &huge})
	require.Equal(t, maxTokensLimit, body.Params.MaxTokens)

	small := int64(64000)
	body = lm.buildBody(fantasy.Call{Prompt: prompt, MaxOutputTokens: &small})
	require.Equal(t, 64000, body.Params.MaxTokens)

	body = lm.buildBody(fantasy.Call{Prompt: prompt})
	require.Equal(t, defaultMaxTokens, body.Params.MaxTokens)
}

func TestNewRequiresKey(t *testing.T) {
	t.Parallel()
	_, err := New()
	require.Error(t, err)
}
