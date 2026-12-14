package script

import (
	"errors"
	"fmt"
	"strings"
	"sync"

	"go.starlark.net/starlark"
)

const maxParallelToolsConcurrency = 8

func (r *run) toolHost() (ToolHost, error) {
	if r.host == nil {
		return nil, errors.New("tool calling is not enabled in this sandbox")
	}
	th, ok := r.host.(ToolHost)
	if !ok {
		return nil, errors.New("tool calling is not supported by this host")
	}
	return th, nil
}

func (r *run) callToolBuiltin(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var name string
	var argsVal starlark.Value = starlark.None
	check := true
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "name", &name, "args?", &argsVal, "check?", &check); err != nil {
		return nil, err
	}
	res, err := r.executeToolCall(name, argsVal, check)
	if err != nil {
		return nil, err
	}
	return res, nil
}

func (r *run) parallelToolsBuiltin(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var calls *starlark.List
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "calls", &calls); err != nil {
		return nil, err
	}
	if _, err := r.toolHost(); err != nil {
		return nil, err
	}

	type toolSpec struct {
		name string
		args starlark.Value
	}
	specs := make([]toolSpec, calls.Len())
	for i := range specs {
		d, ok := calls.Index(i).(*starlark.Dict)
		if !ok {
			return nil, fmt.Errorf("parallel_tools: element %d must be a dict {\"name\": ..., \"args\": {...}}", i)
		}
		nameVal, found, err := d.Get(starlark.String("name"))
		if err != nil || !found {
			return nil, fmt.Errorf("parallel_tools: element %d is missing \"name\"", i)
		}
		nameStr, ok := nameVal.(starlark.String)
		if !ok || strings.TrimSpace(string(nameStr)) == "" {
			return nil, fmt.Errorf("parallel_tools: element %d \"name\" must be a non-empty string", i)
		}
		var argsVal starlark.Value = starlark.None
		if av, hasArgs, err := d.Get(starlark.String("args")); err == nil && hasArgs {
			argsVal = av
		}
		specs[i] = toolSpec{name: string(nameStr), args: argsVal}
	}

	out := make([]starlark.Value, len(specs))
	sem := make(chan struct{}, maxParallelToolsConcurrency)
	var wg sync.WaitGroup
	for i, sp := range specs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-r.ctx.Done():
				d, _ := buildToolResultDict(false, "", nil, r.ctx.Err().Error())
				out[i] = d
				return
			}
			v, err := r.executeToolCall(sp.name, sp.args, false)
			if err != nil {
				d, _ := buildToolResultDict(false, "", nil, err.Error())
				out[i] = d
				return
			}
			out[i] = v
		}()
	}
	wg.Wait()
	return starlark.NewList(out), nil
}

func (r *run) listToolsBuiltin(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	var query string
	if err := starlark.UnpackArgs(b.Name(), args, kwargs, "query?", &query); err != nil {
		return nil, err
	}
	th, err := r.toolHost()
	if err != nil {
		return nil, err
	}
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}
	infos, err := th.ListTools(r.ctx, query)
	if err != nil {
		return nil, err
	}
	items := make([]starlark.Value, 0, len(infos))
	for _, info := range infos {
		reqAny := make([]any, 0, len(info.Required))
		for _, reqName := range info.Required {
			reqAny = append(reqAny, reqName)
		}
		v, err := toStarlark(map[string]any{
			"name":     info.Name,
			"summary":  info.Summary,
			"required": reqAny,
		})
		if err != nil {
			return nil, err
		}
		items = append(items, v)
	}
	return starlark.NewList(items), nil
}

func (r *run) toolsUsedBuiltin(_ *starlark.Thread, b *starlark.Builtin, args starlark.Tuple, kwargs []starlark.Tuple) (starlark.Value, error) {
	if err := starlark.UnpackArgs(b.Name(), args, kwargs); err != nil {
		return nil, err
	}
	return starlark.MakeInt64(r.toolCalls.Load()), nil
}

func (r *run) executeToolCall(name string, argsVal starlark.Value, check bool) (starlark.Value, error) {
	th, err := r.toolHost()
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return nil, errors.New("call_tool: name must be non-empty")
	}
	if strings.EqualFold(trimmed, "script") || strings.EqualFold(trimmed, "tool_pipeline") {
		return nil, fmt.Errorf("call_tool: recursive call to %q is not allowed inside a script", trimmed)
	}

	var goArgs map[string]any
	if argsVal != nil && argsVal != starlark.None {
		converted, err := toGo(argsVal)
		if err != nil {
			return nil, fmt.Errorf("call_tool %s args: %w", trimmed, err)
		}
		m, ok := converted.(map[string]any)
		if !ok {
			return nil, fmt.Errorf("call_tool %s args: must be a dict", trimmed)
		}
		goArgs = m
	}

	if n := r.toolCalls.Add(1); n > int64(r.limits.MaxToolCalls) {
		r.toolCalls.Add(-1)
		return nil, fmt.Errorf("%w: a script may run at most %d tool calls", ErrBudget, r.limits.MaxToolCalls)
	}
	if err := r.ctx.Err(); err != nil {
		return nil, err
	}

	res, err := th.RunTool(r.ctx, ToolRequest{Name: trimmed, Args: goArgs})
	if err != nil {
		if check {
			return nil, fmt.Errorf("call_tool %s failed: %w", trimmed, err)
		}
		return buildToolResultDict(false, "", nil, err.Error())
	}

	r.intermediateBytes.Add(int64(len(res.Text)))
	if res.IsErr {
		if check {
			return nil, fmt.Errorf("call_tool %s returned error: %s", trimmed, res.Text)
		}
		return buildToolResultDict(false, res.Text, res.Value, res.Text)
	}
	return buildToolResultDict(true, res.Text, res.Value, "")
}

func buildToolResultDict(ok bool, text string, data any, errText string) (starlark.Value, error) {
	dataVal, err := toStarlark(data)
	if err != nil {
		dataVal = starlark.None
	}
	d := starlark.NewDict(4)
	_ = d.SetKey(starlark.String("ok"), starlark.Bool(ok))
	_ = d.SetKey(starlark.String("text"), starlark.String(text))
	_ = d.SetKey(starlark.String("data"), dataVal)
	_ = d.SetKey(starlark.String("error"), starlark.String(errText))
	return d, nil
}
