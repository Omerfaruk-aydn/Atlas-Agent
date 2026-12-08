Edit a file by exact find-and-replace (or create/delete content). Whitespace-only mismatches are auto-matched and re-indented (verify the result). Prefer `lsp_replace_symbol` for whole symbols, `lsp_rename` for renames, and `write` for large edits.

Pass `expected_file_hash` (SHA-256 of exact file bytes) with `old_string` to reject edits if the file drifted before write.

For single-line edits when `view` shows `line|hash|content`, `anchor_line` + `anchor_hash` replaces the whole anchored line safely without quoting `old_string` (`new_string` may be empty or multi-line).
