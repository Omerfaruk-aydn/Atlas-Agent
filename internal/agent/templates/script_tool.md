Run a short Starlark program (ATLAS Code Mode) to orchestrate tools and sub-agents inside a hermetic sandbox without filling the LLM context with intermediate outputs. Use it for multi-file scans, batch grep/view filtering, MCP data extraction, or parallel sub-agent workflows where you want only the final distilled result back.

The program must define `main()`; its return value (up to 32 KiB JSON/text) is the result. Top-level code only defines things. Starlark is Python-like (`def`, `for`, `if`, comprehensions, `lambda`, `json.encode`/`json.decode`, `struct`).

Tool Calling Builtins (Code Mode):
- `call_tool(name, args={}, check=True)`: invoke any authorized tool (`view`, `grep`, `glob`, `git_diff`, `security_scan`, MCP tools, etc.). Returns `{"ok": bool, "text": str, "data": parsed_json_or_None, "error": str}`. Intermediate outputs stay in sandbox memory instead of your context. With `check=True` (default), tool errors raise; with `check=False`, inspect `r["ok"]` / `r["error"]`.
- `parallel_tools([{"name": "view", "args": {...}}, ...])`: run up to 8 tool calls concurrently in order; per-call errors return `ok=False` without aborting siblings.
- `list_tools(query="")`: list authorized tools (`name`, `summary`, `required`).
- `tools_used()`: how many programmatic tool calls have run.

Sub-agent & Utility Builtins:
- `agent(prompt, agent_name="", schema=None)`: run a sub-agent and wait.
- `parallel([lambda: agent(...), ...])`: run sub-agents concurrently.
- `log(...)`, `phase(name)`, `agents_used()`, `sum(values, start=0)`, `json`, `struct`.

Limits: `max_tool_calls` (default 64, hard cap 200), `max_agents` (default 16, hard cap 64), step budget, and `timeout_seconds` (default 1800). All workspace permissions, hooks, and security gates still apply.

Example (Code Mode — scan & filter files without context bloat):
```python
def main():
    files = call_tool("glob", {"pattern": "internal/**/*.go"})["text"].splitlines()[:12]
    views = parallel_tools([{"name": "view", "args": {"file_path": f, "outline": True}} for f in files])
    matches = [f for f, v in zip(files, views) if v["ok"] and "NewServer" in v["text"]]
    return {"matching_files": matches, "scanned": len(files)}
```
