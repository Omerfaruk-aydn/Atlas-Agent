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

Use `schema` whenever your script reads a field of an answer (`r["verdict"]`); a free-text reply cannot be indexed. A schema checks the shape of an answer, not whether it is true.

Example: review every changed file in parallel, then fix the ones that failed.

```
SCHEMA = {"type": "object", "required": ["ok", "issues"],
          "properties": {"ok": {"type": "boolean"}, "issues": {"type": "array", "items": {"type": "string"}}}}

def review(path):
    return lambda: agent("Review " + path + " for bugs. Report ok=false with the issues.", agent_name="reviewer", schema=SCHEMA)

def main():
    files = ["a.go", "b.go", "c.go"]
    phase("review")
    results = parallel([review(f) for f in files])
    bad = [f for f, r in zip(files, results) if not hasattr(r, "error") and not r["ok"]]
    log("needs work:", bad)
    return {"needs_work": bad, "reviewed": len(files)}
```
