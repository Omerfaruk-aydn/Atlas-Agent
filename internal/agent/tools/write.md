Create or overwrite a file with given content; auto-creates parent dirs. Read the file first to avoid conflicts. For changes to an existing file use edit or multiedit: rewriting a large file that mostly stays the same is refused once, because regenerating it costs far more output than the edit.

One reply has a fixed output limit, and a reply cut off at it discards the whole call. Write a new file longer than about 300 lines in parts: create it with the first part, then add each next part with `append: true` (each call well under the limit, splitting at a function or section boundary).
