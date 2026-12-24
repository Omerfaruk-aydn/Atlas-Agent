Control Sage mode, the deep-expertise thinking layer, for this session.

Sage equips every turn with the expert personas the work calls for (design,
frontend, backend, database, security, devops, data-ml, mobile, product, qa,
architecture, general) plus a rigorous protocol: frame the problem, gather
ground truth, weigh alternatives, attack your own solution, verify with
evidence and close with a short decision record.

The user can turn Sage on or off from the app, the web settings page and the
TUI. Use this tool when:

- The user explicitly asks to turn Sage on/off, pin a domain persona, or check
  its status — do what they asked.
- Sage is off and the request is genuinely hard, high-stakes or multi-domain
  (architecture, security-sensitive work, complex UI or backend design, tricky
  debugging, broad migrations): you may turn it on yourself for this session
  and say briefly why. Do not turn it on for trivial edits or small questions.
- You already have Sage on and the work clearly moved into a domain the
  automatically selected personas missed: pin that persona for this session.

## Actions

- `status`: Report whether Sage is on, which personas are active, which are
  pinned, and the configured defaults.
- `list`: List every available persona (built-in and custom) with its title and
  when it applies.
- `on`: Turn Sage on for this session (does not change the user's saved
  global default). Optional `personas` pins specific personas; optional `reason`
  is shown to the user. The protocol applies from the next step of this turn.
- `off`: Turn Sage off for this session.
- `pin`: Pin exact personas for this session (validated against the catalog),
  or clear session pins by passing an empty list.
- `reset`: Remove the session's on/off override and session pins so the saved
  configuration applies again.

## Notes

- Turning Sage on does not grant new tools or permissions; it changes how you
  think and what evidence you must produce before calling work done.
- Do not claim Sage is on unless the tool result says so. Keep `reason` short
  and factual.
