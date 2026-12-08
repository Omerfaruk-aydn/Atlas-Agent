Make a picture with the image model of the person's own subscription
(ChatGPT, then Antigravity, then SuperGrok), save it in the project and
show it in the conversation. No image API key is needed. Use it whenever
the person asks for a picture, illustration, photo-like image, icon,
poster, logo idea, banner, texture or concept art, or to edit or restyle
an image they have.

When the person names a picture backend, call this tool directly with
provider set.

For a whole app screen, a website or a design system, use design_canvas
instead; its image action places pictures inside a design.

How to get a good picture:
- Write the prompt as a full brief, not keywords: the subject, what it is
  doing, the setting, the style or medium (photo, 3D render, watercolor,
  flat vector), light, camera or composition, colours and mood.
- Words that must appear go in quotes, with text: true. Without text the
  model is asked for no lettering, which suits photos and illustrations.
- To change an existing image or keep a character, product or style the
  same, pass the files in references and say what to change and what to
  keep.
- Pick aspect for where it goes: 16:9 for a banner or desktop wallpaper,
  9:16 for a phone screen or story, 3:4 or 4:3 for a poster or photo.
- count up to 4 makes variants to choose from; each one uses quota.
- quality high takes longer; use it for a final picture, not drafts.
- Grok edits one reference picture; with several, only the first is used
  there.

The picture is saved at path (relative to the project), or under
.atlas/images/ with a name from the prompt. An existing file is never
replaced unless overwrite is true; a free name is used instead.

The first picture is attached to the result: look at it before you tell
the person what you made, and make it again with a sharper prompt when it
misses the request (wrong count of things, garbled words, wrong style).

When an account's image quota is used up, the next signed-in account or
provider is used at once. When none is left the result says which accounts
wait and until when.

Provider choice matters: auto tries ChatGPT, then Antigravity, then Grok,
so an unnamed request almost always lands on
Antigravity. When the person names a backend — "Antigravity ile",
"ChatGPT ile" — set provider to that backend
(antigravity, chatgpt or grok) on the first call. Do not
retry the unnamed auto order hoping for a different backend, and do not
claim a picture came from the named backend when the result names a
different one: the result line and any "Not made" note say which backend
actually made it.
