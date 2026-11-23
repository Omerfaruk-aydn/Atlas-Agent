Return the full output of an earlier tool call in this session, by its call_id.

Use it when the history shows a condensed or masked step and you need that call's exact output again: a file read, a command's log, a search result or a screenshot. Each condensed record lists its calls with `[call_id ...]`.

- It reads the stored session and runs nothing, so it is safe for calls that changed state: never repeat such a call just to see its output.
- Text comes back in pages of lines: use offset and limit for long output.
- The output is the one returned then. If the file or page may have changed since, read it again instead.
