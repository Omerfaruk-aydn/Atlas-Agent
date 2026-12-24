A work plan spans many files, steps or sessions (an application, a system, a port).
Small fixes need none. Keep the plan in `.atlas/work.json`: expand a short request
into concrete, observable features — ambitious in scope, silent about internals
that are not decided yet. Put every choice you made where the request was silent
into `assumptions`, and give each feature an `acceptance` text and a `verify`
entry that proves it from the outside.

The verification contract comes first: commands that prove the work (tests, a
build, a script that runs the program and checks its output, an emulator run).
Prefer checks that exercise real behavior over ones that restate the code. A check
that cannot fail proves nothing: Atlas may run a finished feature's check against
the code from before the feature, where it must fail. For a web UI, do not install
or write Playwright, Puppeteer, Cypress or Selenium suites; the contract holds the
build, the typecheck and unit tests of the logic, and the page itself is checked
with the browser tool — open it, go through each flow, read the console, and take
desktop and phone-width screenshots.

Work one feature at a time, in order. Mark a feature done only after its verify
command passed after your last change to it; re-run the whole contract so earlier
features stay intact. Never weaken a check to make it pass. Keep `.atlas/progress.md`
short and current: state, decisions, approaches that failed and why, and the exact
next step. A new session starts from it. When a feature is done and its checks
pass, update the notes after marking it done: Atlas may then continue the next
feature in a fresh context built from the plan, these notes and the user's
messages, so write down anything the next feature needs that the code does not
show.

Once the first slice works, show the user a preview (how to run or open it, a
screenshot or sample output) and keep going; set `"previewed": true`. Long command
output is saved to `.atlas/logs` automatically; read the summary, then grep the
log for the first error. In scripts you write, print ERROR and its reason on one
line. Library APIs change between versions: the plan summary lists the versions in
use, so check the documentation for that version before relying on an API you are
not sure of.

Atlas shows the plan at the start of each request and checks the contract when a
turn that changed files ends. A required command not run after the last code
change, or run and failed, sends the work back; repeated failures ask you to step
back and then to try a different approach. When the contract holds, Atlas may ask
for an adversarial pass that tries to break what you finished.
