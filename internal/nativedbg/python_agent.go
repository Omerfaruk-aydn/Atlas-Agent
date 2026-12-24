package nativedbg

// pythonAgentScript is the built-in stdlib-only Python debugging agent. It
// uses sys.settrace for source-level breakpoints and stepping, supports
// multiple threads (all-stop snapshots with per-thread stacks) and speaks a
// line-delimited JSON protocol over a loopback socket to the Go adapter. No
// debugpy, pdb hook or third-party package is required.
//
// Child Python processes inherit PYTHONPATH containing sitecustomize.py which
// imports this module and connects back to the same adapter, so subprocesses
// are debugged transparently.
const pythonAgentScript = `import atexit
import json
import os
import runpy
import select
import socket
import sys
import threading
import time
import traceback

AGENT_FILE = os.path.abspath(__file__)
AGENT_DIR = os.path.dirname(AGENT_FILE)
SITECUSTOMIZE_FILE = os.path.join(AGENT_DIR, "sitecustomize.py")
STDLIB_DIR = os.path.normcase(os.path.abspath(os.path.dirname(os.__file__)))
try:
    CONFIG = json.loads(os.environ.get("ATLAS_PY_AGENT_CONFIG", "{}") or "{}")
except Exception:
    CONFIG = {}

def is_stdlib_file(path):
    if not path or path.startswith("<"):
        return True
    try:
        norm = os.path.normcase(os.path.abspath(path))
        return norm == STDLIB_DIR or norm.startswith(STDLIB_DIR + os.sep)
    except Exception:
        return False

def is_user_file(path):
    if not path or path.startswith("<"):
        return False
    try:
        if os.path.normcase(os.path.abspath(path)) in (
            os.path.normcase(AGENT_FILE), os.path.normcase(SITECUSTOMIZE_FILE)):
            return False
    except Exception:
        pass
    if os.path.normcase(os.path.abspath(path)) == os.path.normcase(AGENT_FILE):
        return False
    return not is_stdlib_file(path)

def normalize_variants(path):
    out = set()
    if not path:
        return out
    try:
        out.add(os.path.normcase(os.path.abspath(path)))
    except Exception:
        pass
    try:
        out.add(os.path.normcase(path))
    except Exception:
        pass
    try:
        out.add(os.path.normcase(os.path.realpath(path)))
    except Exception:
        pass
    return out

class AgentConn(object):
    def __init__(self, sock):
        self.sock = sock
        self.buf = b""
        self.closed = False
        self.send_lock = threading.RLock()
        self.recv_lock = threading.RLock()

    def send(self, obj):
        data = (json.dumps(obj, ensure_ascii=False) + "\n").encode("utf-8")
        with self.send_lock:
            try:
                self.sock.sendall(data)
            except Exception:
                self.closed = True

    def _recv_chunk(self):
        try:
            return self.sock.recv(65536)
        except Exception:
            self.closed = True
            return b""

    def read_line(self):
        with self.recv_lock:
            while b"\n" not in self.buf:
                if self.closed:
                    return None
                chunk = self._recv_chunk()
                if not chunk:
                    return None
                self.buf += chunk
            line, self.buf = self.buf.split(b"\n", 1)
        try:
            return json.loads(line.decode("utf-8"))
        except Exception:
            return {}

    def poll(self):
        with self.recv_lock:
            while True:
                if self.closed:
                    break
                try:
                    ready, _, _ = select.select([self.sock], [], [], 0)
                except Exception:
                    self.closed = True
                    break
                if not ready:
                    break
                chunk = self._recv_chunk()
                if not chunk:
                    self.closed = True
                    break
                self.buf += chunk
            msgs = []
            while b"\n" in self.buf:
                line, self.buf = self.buf.split(b"\n", 1)
                try:
                    msgs.append(json.loads(line.decode("utf-8")))
                except Exception:
                    pass
            return msgs

conn = None
breakpoints = []
fp_variants_cache = {}
first_stop = True
stop_on_entry = bool(CONFIG.get("stopOnEntry", True))
step_mode = "continue"
step_depth = 0
step_thread_ident = None
step_frame = None
step_line = 0
pause_requested = False
pause_on_uncaught = False
last_poll = 0.0

state_lock = threading.RLock()
state_cv = threading.Condition(state_lock)
inbox_lock = threading.RLock()
inbox_cv = threading.Condition(inbox_lock)
inbox = []
init_done = threading.Event()
reader_started = False
stop_lock = threading.Lock()
attached = False
paused = False
pause_owner = None
step_in_progress = False

frames_by_id = {}
thread_frame_ids = {}
threads_by_ident = {}
thread_idents = {}
thread_names = {}
next_thread_id = 1
var_refs = {}
next_var_ref = 1
stop_thread_id = 1
stop_owner_ident = None

def truncate(text, limit=600):
    text = str(text)
    if len(text) <= limit:
        return text
    return text[:limit] + "...(truncated)"

def file_variants(path):
    v = fp_variants_cache.get(path)
    if v is None:
        v = normalize_variants(path)
        fp_variants_cache[path] = v
    return v

def same_file(a, b):
    if not a or not b:
        return False
    va = file_variants(a)
    vb = normalize_variants(b)
    return bool(va & vb)

def match_hit_condition(cond, count):
    cond = (cond or "").strip()
    if not cond:
        return True
    try:
        return count == int(cond)
    except ValueError:
        pass
    for op in ("==", "!=", ">=", "<=", ">", "<", "%"):
        if cond.startswith(op):
            try:
                n = int(cond[len(op):].strip())
            except ValueError:
                return True
            if op == "==":
                return count == n
            if op == "!=":
                return count != n
            if op == ">=":
                return count >= n
            if op == "<=":
                return count <= n
            if op == ">":
                return count > n
            if op == "<":
                return count < n
            if op == "%":
                return n != 0 and count % n == 0
    return True

def frame_depth(frame):
    depth = 0
    f = frame
    while f is not None and depth < 512:
        depth += 1
        f = f.f_back
    return depth

def register_thread(ident, name):
    global next_thread_id
    if name and name.startswith("Dummy"):
        name = "MainThread"
    with state_lock:
        tid = threads_by_ident.get(ident)
        if tid is None:
            tid = next_thread_id
            next_thread_id += 1
            threads_by_ident[ident] = tid
            thread_idents[tid] = ident
        if name:
            thread_names[tid] = name
        return tid

def current_tid():
    return register_thread(threading.get_ident(), threading.current_thread().name)

def alive_threads():
    out = []
    for th in threading.enumerate():
        if th.ident is None:
            continue
        tid = register_thread(th.ident, th.name)
        out.append((tid, th.ident, th.name))
    out.sort(key=lambda x: x[0])
    return out

def snapshot_frames(owner_frame, owner_ident, owner_tid):
    global frames_by_id, thread_frame_ids
    current = sys._current_frames()
    alive = alive_threads()
    alive.sort(key=lambda x: (0 if x[1] == owner_ident else 1, x[0]))
    new_frames = {}
    new_thread_frames = {}
    fid = 0
    for tid, ident, name in alive:
        top = owner_frame if ident == owner_ident else current.get(ident)
        ids = []
        f = top
        guard = 0
        while f is not None and guard < 256 and len(ids) < 64:
            guard += 1
            fn = f.f_code.co_filename
            if fn != AGENT_FILE and fn != SITECUSTOMIZE_FILE and not is_stdlib_file(fn):
                fid += 1
                new_frames[fid] = f
                ids.append(fid)
            f = f.f_back
        new_thread_frames[tid] = ids
    frames_by_id = new_frames
    thread_frame_ids = new_thread_frames
    return alive

def new_var_ref(value):
    global next_var_ref
    with state_lock:
        ref = next_var_ref
        next_var_ref += 1
        var_refs[ref] = value
        return ref

def render_log_message(template, frame):
    out = []
    i = 0
    n = len(template)
    while i < n:
        ch = template[i]
        if ch == "{":
            depth = 0
            end = -1
            j = i
            while j < n:
                if template[j] == "{":
                    depth += 1
                elif template[j] == "}":
                    depth -= 1
                    if depth == 0:
                        end = j
                        break
                j += 1
            if end > i:
                expr = template[i + 1:end].strip()
                if expr:
                    try:
                        val = eval(expr, frame.f_globals, frame.f_locals)
                        out.append(str(val))
                    except Exception as exc:
                        out.append("<error: " + str(exc) + ">")
                    i = end + 1
                    continue
        out.append(ch)
        i += 1
    return "".join(out)

def breakpoints_for_frame(frame):
    matched = []
    for bp in breakpoints:
        if bp.get("line") == frame.f_lineno:
            if same_file(frame.f_code.co_filename, bp.get("file")):
                matched.append(bp)
    return matched

def apply_breakpoints(file, specs):
    global breakpoints
    with state_lock:
        breakpoints = [bp for bp in breakpoints if not same_file(bp.get("file"), file)]
        results = []
        line_count = None
        try:
            real = file
            if not os.path.isabs(real):
                base = CONFIG.get("cwd") or os.getcwd()
                real = os.path.join(base, real)
            with open(real, "rb") as fh:
                line_count = fh.read().count(b"\n") + 1
        except Exception:
            line_count = None
        for spec in specs:
            line = int(spec.get("line", 0) or 0)
            verified = line >= 1 and (line_count is None or line <= line_count)
            message = ""
            if not verified:
                message = "line " + str(line) + " is not executable in " + os.path.basename(file)
            bp = {
                "file": file, "line": line,
                "condition": spec.get("condition", "") or "",
                "hitCondition": spec.get("hitCondition", "") or "",
                "logMessage": spec.get("logMessage", "") or "",
                "hits": 0,
            }
            breakpoints.append(bp)
            results.append({"verified": verified, "line": line, "message": message})
        return results

def threads_payload():
    with state_lock:
        names = dict(thread_names)
    return [{"id": tid, "name": names.get(tid, "Thread " + str(tid))}
            for tid, ident, _ in alive_threads()]

def set_step_mode(cmd, frame, ident):
    global step_mode, step_depth, step_thread_ident, step_frame, step_line
    global paused, pause_owner, step_in_progress
    with state_cv:
        if cmd == "continue":
            step_mode = "continue"
            step_in_progress = False
            paused = False
            pause_owner = None
            state_cv.notify_all()
            return
        step_thread_ident = ident
        step_depth = frame_depth(frame)
        step_frame = frame
        step_line = frame.f_lineno
        if cmd == "next":
            step_mode = "next"
        elif cmd == "stepIn":
            step_mode = "step_in"
        elif cmd == "stepOut":
            step_mode = "step_out"
        paused = True
        pause_owner = ident
        step_in_progress = True
        state_cv.notify_all()

def frame_info(fid, frame):
    return {
        "id": fid,
        "name": frame.f_code.co_name,
        "file": frame.f_code.co_filename,
        "line": frame.f_lineno,
        "column": 0,
    }

def current_stop_frame():
    with state_lock:
        ids = thread_frame_ids.get(stop_thread_id) or []
        if ids:
            f = frames_by_id.get(ids[0])
            if f is not None:
                return f
        for fid, f in frames_by_id.items():
            return f
    return None

def handle_command(cmd, args, current_frame):
    global pause_on_uncaught, pause_requested
    if cmd == "threads":
        return {"threads": threads_payload()}
    if cmd == "stackTrace":
        thread = int(args.get("thread", 0) or 0)
        with state_lock:
            if thread == 0:
                thread = stop_thread_id
            ids = list(thread_frame_ids.get(thread) or [])
            start = int(args.get("start", 0) or 0)
            levels = int(args.get("levels", 0) or 0)
            if start < 0:
                start = 0
            end = len(ids)
            if levels > 0 and start + levels < end:
                end = start + levels
            out = []
            for fid in ids[start:min(end, len(ids))]:
                f = frames_by_id.get(fid)
                if f is not None:
                    out.append(frame_info(fid, f))
            return {"frames": out, "total": len(ids)}
    if cmd == "scopes":
        fid = int(args.get("frameId", 0) or 0)
        with state_lock:
            f = frames_by_id.get(fid)
            if f is None:
                f = current_stop_frame()
        if f is None:
            return {"scopes": []}
        refs = []
        for kind, name in ((0, "Locals"), (1, "Globals")):
            refs.append({"name": name, "variablesReference": new_var_ref((f, kind))})
        return {"scopes": refs}
    if cmd == "variables":
        ref = int(args.get("variablesReference", 0) or 0)
        start = int(args.get("start", 0) or 0)
        count = int(args.get("count", 0) or 0)
        with state_lock:
            target = var_refs.get(ref)
        if target is None:
            return {"variables": []}
        frame, kind = target
        mapping = frame.f_locals if kind == 0 else frame.f_globals
        items = list(mapping.items())
        if start < 0:
            start = 0
        if count > 0:
            items = items[start:start + count]
        else:
            items = items[start:]
        out = []
        for name, value in items:
            if kind == 1 and (name.startswith("__") or name in ("trace",)):
                continue
            try:
                disp = truncate(repr(value))
            except Exception:
                disp = "<unrepresentable>"
            out.append({"name": name, "value": disp, "type": type(value).__name__, "variablesReference": 0})
        return {"variables": out}
    if cmd == "evaluate":
        fid = int(args.get("frameId", 0) or 0)
        with state_lock:
            f = frames_by_id.get(fid)
            if f is None:
                f = current_stop_frame()
        if f is None:
            raise RuntimeError("no frame available")
        expr = args.get("expression", "")
        value = eval(expr, f.f_globals, f.f_locals)
        return {"result": truncate(repr(value)), "type": type(value).__name__, "variablesReference": 0}
    if cmd == "setBreakpoints":
        file = args.get("file", "")
        specs = args.get("breakpoints") or []
        results = apply_breakpoints(file, specs)
        return {"breakpoints": results}
    if cmd == "init":
        for entry in (args.get("breakpoints") or []):
            apply_breakpoints(entry.get("file", ""), entry.get("breakpoints") or [])
        filters = [str(x).lower() for x in (args.get("exceptionFilters") or [])]
        pause_on_uncaught = ("uncaught" in filters) or ("all" in filters)
        return {}
    if cmd == "setExceptionBreakpoints":
        filters = [str(x).lower() for x in (args.get("filters") or [])]
        pause_on_uncaught = ("uncaught" in filters) or ("all" in filters)
        return {}
    if cmd == "configurationDone":
        return {}
    if cmd == "pause":
        pause_requested = True
        return {}
    if cmd == "disconnect":
        return {}
    raise RuntimeError("unsupported command: " + str(cmd))

SAFE_RUNNING_COMMANDS = (
    "setBreakpoints", "setExceptionBreakpoints", "configurationDone",
    "disconnect", "pause", "threads", "init",
)

def reader_loop():
    while True:
        msg = conn.read_line()
        if msg is None:
            conn.closed = True
            with inbox_cv:
                inbox_cv.notify_all()
            if attached:
                return
            os._exit(0)
        if not isinstance(msg, dict) or "event" in msg:
            continue
        cmd = msg.get("cmd")
        rid = msg.get("id")
        if cmd in SAFE_RUNNING_COMMANDS:
            try:
                result = handle_command(cmd, msg.get("args") or {}, None)
                if cmd == "init":
                    init_done.set()
                if rid is not None:
                    conn.send({"id": rid, "ok": True, "result": result})
            except Exception as exc:
                if rid is not None:
                    conn.send({"id": rid, "ok": False, "error": str(exc)})
            continue
        with inbox_cv:
            inbox.append(msg)
            inbox_cv.notify_all()

def start_reader():
    global reader_started
    if reader_started:
        return
    reader_started = True
    th = threading.Thread(target=reader_loop, name="atlas-reader", daemon=True)
    th.start()

def pop_inbox():
    with inbox_cv:
        while not inbox:
            if conn is not None and conn.closed:
                return None
            inbox_cv.wait(0.1)
        return inbox.pop(0)

def stop_at(frame, reason, description):
    global paused, pause_owner, step_in_progress, step_mode
    global var_refs, next_var_ref, stop_thread_id, stop_owner_ident
    ident = threading.get_ident()
    tid = current_tid()
    with stop_lock:
        with state_cv:
            paused = True
            pause_owner = ident
            step_in_progress = False
            stop_thread_id = tid
            stop_owner_ident = ident
            alive = snapshot_frames(frame, ident, tid)
            var_refs = {}
            next_var_ref = 1
            state_cv.notify_all()
        conn.send({"event": "stopped", "reason": reason, "thread": tid,
                   "description": description or "", "text": "",
                   "threads": [{"id": t[0], "name": t[2]} for t in alive]})
        while True:
            msg = pop_inbox()
            if msg is None:
                if attached:
                    with state_cv:
                        paused = False
                        pause_owner = None
                        step_in_progress = False
                        step_mode = "continue"
                        state_cv.notify_all()
                    return
                os._exit(0)
            if not isinstance(msg, dict) or "event" in msg:
                continue
            rid = msg.get("id")
            cmd = msg.get("cmd")
            args = msg.get("args") or {}
            try:
                if cmd in ("continue", "next", "stepIn", "stepOut"):
                    set_step_mode(cmd, frame, ident)
                    if rid is not None:
                        conn.send({"id": rid, "ok": True, "result": {}})
                    if cmd == "continue":
                        return
                    # Stepping keeps this thread as the stop owner and lets
                    # other threads run while the step is in progress.
                    return
                result = handle_command(cmd, args, frame)
                if rid is not None:
                    conn.send({"id": rid, "ok": True, "result": result})
            except Exception as exc:
                if rid is not None:
                    conn.send({"id": rid, "ok": False, "error": str(exc)})

def trace(frame, event, arg):
    global first_stop, pause_requested, last_poll, step_mode, step_in_progress
    fname = frame.f_code.co_filename
    if fname == AGENT_FILE or fname == SITECUSTOMIZE_FILE:
        return None
    if conn is not None and conn.closed:
        if attached:
            return None
        os._exit(0)
    if event == "call":
        if not is_user_file(fname):
            return None
        ident = threading.get_ident()
        register_thread(ident, threading.current_thread().name)
        with state_cv:
            while paused and pause_owner != ident and not step_in_progress:
                state_cv.wait(0.05)
            if paused and pause_owner != ident and step_in_progress:
                return None
        return trace
    if not is_user_file(fname):
        return trace

    ident = threading.get_ident()
    tid = current_tid()
    with state_cv:
        while paused and pause_owner != ident and not step_in_progress:
            state_cv.wait(0.05)
        if paused and pause_owner != ident and step_in_progress:
            return trace
    if event != "line":
        return trace

    do_entry = False
    with state_lock:
        if first_stop:
            first_stop = False
            do_entry = stop_on_entry
    if do_entry:
        stop_at(frame, "entry", "Paused on entry.")

    if conn is not None and conn.closed:
        if attached:
            return None
        os._exit(0)
    if pause_requested:
        with state_lock:
            pause_requested = False
        stop_at(frame, "pause", "Paused by request.")

    matched = breakpoints_for_frame(frame)
    if matched and not step_in_progress:
        should_stop = False
        for bp in matched:
            bp["hits"] = int(bp.get("hits", 0)) + 1
            if not match_hit_condition(bp.get("hitCondition", ""), bp["hits"]):
                continue
            cond = (bp.get("condition", "") or "").strip()
            if cond:
                try:
                    ok = bool(eval(cond, frame.f_globals, frame.f_locals))
                except Exception:
                    ok = True
                if not ok:
                    continue
            logmsg = (bp.get("logMessage", "") or "").strip()
            if logmsg:
                text = render_log_message(logmsg, frame)
                conn.send({"event": "output", "text": text + "\n", "category": "stdout"})
                continue
            should_stop = True
        if should_stop:
            stop_at(frame, "breakpoint", "Paused on breakpoint.")

    if step_mode != "continue":
        done = False
        if ident == step_thread_ident:
            if step_mode == "step_in":
                if frame is not step_frame or frame.f_lineno != step_line:
                    done = True
            elif step_mode == "next":
                if frame_depth(frame) <= step_depth and (frame is not step_frame or frame.f_lineno != step_line):
                    done = True
            elif step_mode == "step_out":
                if frame_depth(frame) < step_depth:
                    done = True
        if done:
            with state_cv:
                step_mode = "continue"
                step_in_progress = False
            stop_at(frame, "step", "Step completed.")
    return trace

def run_target():
    cwd = CONFIG.get("cwd") or os.getcwd()
    try:
        os.chdir(cwd)
    except Exception:
        pass
    target = CONFIG.get("target") or ""
    args = CONFIG.get("args") or []
    mode = CONFIG.get("mode") or "program"
    here = AGENT_DIR
    sys.path = [p for p in sys.path if os.path.abspath(p or ".") != here]
    if mode == "module":
        sys.argv = [target] + list(args)
        sys.path.insert(0, os.path.abspath(cwd))
        runpy.run_module(target, run_name="__main__", alter_sys=True)
    else:
        target_path = target
        if not os.path.isabs(target_path):
            target_path = os.path.join(cwd, target_path)
        target_path = os.path.abspath(target_path)
        sys.argv = [target_path] + list(args)
        sys.path.insert(0, os.path.dirname(target_path))
        runpy.run_path(target_path, run_name="__main__")

def report_uncaught(exc, tb):
    if not pause_on_uncaught:
        return
    frame = None
    while tb is not None:
        if tb.tb_frame.f_code.co_filename != AGENT_FILE:
            frame = tb.tb_frame
        tb = tb.tb_next
    if frame is not None:
        try:
            stop_at(frame, "exception", "%s: %s" % (type(exc).__name__, exc))
        except Exception:
            pass

def install_child_exit_hook():
    def on_exit():
        try:
            if conn is not None and not conn.closed:
                conn.send({"event": "processExited", "pid": os.getpid(), "thread": 0})
        except Exception:
            pass
    atexit.register(on_exit)

def main():
    global conn, stop_on_entry, first_stop
    host = sys.argv[1]
    port = int(sys.argv[2])
    sock = socket.create_connection((host, port), timeout=15)
    sock.settimeout(None)
    conn = AgentConn(sock)
    # Children inherit this environment variable and connect back as they start.
    os.environ["ATLAS_PY_ATTACH"] = host + ":" + str(port)
    register_thread(threading.main_thread().ident, threading.main_thread().name)
    start_reader()
    conn.send({"event": "hello", "pid": os.getpid(), "child": False, "thread": 1,
               "text": os.path.basename(sys.argv[0] or "python")})
    stop_on_entry = bool(CONFIG.get("stopOnEntry", True))
    first_stop = True
    sys.settrace(trace)
    threading.settrace(trace)
    try:
        run_target()
    except SystemExit:
        raise
    except BaseException as exc:
        report_uncaught(exc, exc.__traceback__)
        traceback.print_exc()
        sys.exit(1)

def site_bootstrap():
    global conn, CONFIG, stop_on_entry, first_stop, pause_on_uncaught
    if getattr(sys, "_atlas_agent_bootstrapped", False):
        return
    target = os.environ.get("ATLAS_PY_ATTACH", "")
    if not target:
        return
    sys._atlas_agent_bootstrapped = True
    try:
        host, port = target.rsplit(":", 1)
        sock = socket.create_connection((host, int(port)), timeout=10)
    except Exception:
        return
    CONFIG = {"cwd": os.getcwd(), "stopOnEntry": False}
    stop_on_entry = False
    first_stop = True
    conn = AgentConn(sock)
    register_thread(threading.main_thread().ident, threading.main_thread().name)
    start_reader()
    conn.send({"event": "hello", "pid": os.getpid(), "child": True, "thread": 1,
               "text": os.path.basename(sys.argv[0] or "python")})
    # Wait for the adapter to push breakpoints and exception filters before
    # the target script starts executing.
    init_done.wait(10)
    install_child_exit_hook()
    here = AGENT_DIR
    sys.path = [p for p in sys.path if os.path.abspath(p or ".") != here]
    sys.settrace(trace)
    threading.settrace(trace)
    try:
        threading.excepthook = lambda args: report_uncaught(args.exc_value, args.exc_traceback)
    except Exception:
        pass

_attach_callback = None

def _attach_log(msg):
    path = os.environ.get("ATLAS_PY_ATTACH_LOG")
    if not path:
        return
    try:
        with open(path, "a") as fh:
            fh.write(str(msg) + "\n")
    except Exception:
        pass

def _attach_frames():
    trace_targets = []
    for ident, top in list(sys._current_frames().items()):
        f = top
        guard = 0
        while f is not None and guard < 256:
            guard += 1
            fn = f.f_code.co_filename
            if fn not in (AGENT_FILE, SITECUSTOMIZE_FILE):
                try:
                    f.f_trace = trace
                except Exception:
                    pass
                if is_user_file(fn):
                    trace_targets.append((ident, f))
            f = f.f_back
    return trace_targets

def _attach_activate():
    global first_stop, pause_requested
    _attach_log("activate start")
    try:
        threading.settrace(trace)
        if hasattr(threading, "settrace_all_threads"):
            threading.settrace_all_threads(trace)
    except Exception:
        pass
    sys.settrace(trace)
    main_ident = threading.get_ident()
    targets = _attach_frames()
    _attach_log("activate targets=%r" % (len(targets),))
    target = None
    for ident, f in targets:
        if ident == main_ident:
            target = f
            break
    if target is None and targets:
        target = targets[0][1]
    if target is None:
        target = sys._getframe(1)
    _attach_log("activate stopping file=%s line=%d" % (target.f_code.co_filename, target.f_lineno))
    stop_at(target, "pause", "Attached to process")
    _attach_log("activate stop returned")

def prepare_attach(host, port):
    global conn, CONFIG, stop_on_entry, first_stop, attached, _attach_callback
    global pause_on_uncaught, paused, pause_owner, step_in_progress
    attached = True
    CONFIG = {"cwd": os.getcwd(), "stopOnEntry": False}
    stop_on_entry = False
    first_stop = True
    paused = False
    pause_owner = None
    step_in_progress = False
    sock = socket.create_connection((host, int(port)), timeout=10)
    sock.settimeout(None)
    conn = AgentConn(sock)
    start_reader()
    conn.send({"event": "hello", "pid": os.getpid(), "child": False, "thread": 1,
               "text": os.path.basename(sys.argv[0] or "python")})
    # Make child Python processes spawned by the attached program inherit the
    # tracer as well.
    try:
        os.environ["ATLAS_PY_ATTACH"] = host + ":" + str(int(port))
        old_path = os.environ.get("PYTHONPATH", "")
        if AGENT_DIR not in old_path.split(os.pathsep):
            os.environ["PYTHONPATH"] = AGENT_DIR + ((os.pathsep + old_path) if old_path else "")
    except Exception:
        pass
    install_child_exit_hook()
    import ctypes
    CB = ctypes.CFUNCTYPE(ctypes.c_int, ctypes.c_void_p)
    def _cb(arg):
        _attach_log("callback entered")
        _attach_activate()
        _attach_log("callback done")
        return 0
    _attach_callback = CB(_cb)
    fn = ctypes.pythonapi.Py_AddPendingCall
    fn.argtypes = [CB, ctypes.c_void_p]
    fn.restype = ctypes.c_int
    res = fn(_attach_callback, None)
    if res != 0:
        raise RuntimeError("Py_AddPendingCall failed with " + str(res))

if __name__ == "__main__":
    main()
`

// pythonSiteCustomizeScript is placed in the agent directory and discovered
// through PYTHONPATH by child Python processes, which connect back to the
// adapter and enable tracing before their script runs.
const pythonSiteCustomizeScript = `try:
    import atlas_pyagent
    atlas_pyagent.site_bootstrap()
except Exception:
    pass
`
