"use strict";

// The renderer's whole view of the desktop. Network work goes straight to the
// gateway over HTTP; only what a page cannot do lives here. Every call is
// checked to come from the gateway's own page.

const { app, BrowserWindow, dialog, ipcMain, nativeImage, nativeTheme, net, Notification, shell } = require("electron");
const { execFile } = require("node:child_process");
const crypto = require("node:crypto");
const fs = require("node:fs");
const path = require("node:path");
const prefs = require("./prefs.cjs");
const { webviewGate } = require("./webview-gate.cjs");
const { openExternal, publicHost, webUrl } = require("./security.cjs");
const { BrowserHost } = require("./browser.cjs");
const { TerminalHost } = require("./terminal.cjs");
const browserIpc = require("./browser-ipc.cjs");
const { exportDesign } = require("./design-export.cjs");

let servicesRef = null;
const GIT_TIMEOUT_MS = 3000;
const FAVICON_TIMEOUT_MS = 3000;
const MAX_FAVICON_BYTES = 128 * 1024;
const MAX_BADGE_URL = 64 * 1024;

const isDir = (p) => typeof p === "string" && p.length < 4096 && path.isAbsolute(p) && !!fs.statSync(p, { throwIfNoEntry: false })?.isDirectory();

function git(cwd, args) {
  return new Promise((resolve) => {
    execFile("git", ["-C", cwd, "--no-optional-locks", ...args], { timeout: GIT_TIMEOUT_MS, windowsHide: true, maxBuffer: 4 << 20 }, (err, stdout) => resolve(err ? null : stdout));
  });
}

/** Branch and dirtiness, from read-only commands. Null outside a repository. */
async function gitStatus(project) {
  if (!isDir(project)) return null;
  const out = await git(project, ["status", "--porcelain=v1", "--branch"]);
  if (out === null) return null;
  const [head, ...files] = out.split("\n").filter(Boolean);
  const upstream = ((await git(project, ["rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{u}"])) ?? "").trim();
  const branch = /^## (?:No commits yet on )?([^.\s]+(?:\.[^.\s]+)*)/.exec(head ?? "")?.[1] ?? "HEAD";
  return {
    branch,
    dirty: files.length,
    ahead: Number(/ahead (\d+)/.exec(head ?? "")?.[1] ?? 0),
    behind: Number(/behind (\d+)/.exec(head ?? "")?.[1] ?? 0),
    upstream,
  };
}

// ---- Review: changed files and their two sides -----------------------------

const GIT_READ_TIMEOUT_MS = 8000;
const MAX_REVIEW_FILE_BYTES = 1024 * 1024;
const MAX_UNTRACKED_COUNT_BYTES = 512 * 1024;

function gitBuffer(cwd, args) {
  return new Promise((resolve) => {
    execFile("git", ["-C", cwd, "--no-optional-locks", ...args], { timeout: GIT_READ_TIMEOUT_MS, windowsHide: true, maxBuffer: 24 << 20, encoding: "buffer" }, (err, stdout) =>
      resolve(err ? null : stdout),
    );
  });
}

function decodeText(buf) {
  if (!buf) return { text: "", binary: false };
  const head = buf.subarray(0, Math.min(buf.length, 8000));
  if (head.includes(0)) return { text: "", binary: true };
  return { text: buf.toString("utf8"), binary: false };
}

function countLines(buf) {
  let n = 0;
  for (let i = 0; i < buf.length; i++) if (buf[i] === 10) n++;
  if (buf.length > 0 && buf[buf.length - 1] !== 10) n++;
  return n;
}

/** Parses `git diff --numstat -z` output: `add\tdel\tpath\0` (renames carry two extra tokens). */
function parseNumstatZ(out) {
  const tokens = out.split("\0");
  const files = [];
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i];
    if (!token) continue;
    const match = /^(-|\d+)\t(-|\d+)\t(.*)$/s.exec(token);
    if (!match) continue;
    let path = match[3];
    let origPath;
    if (path === "" && i + 2 < tokens.length) {
      origPath = tokens[++i];
      path = tokens[++i];
    }
    if (!path) continue;
    files.push({
      path,
      origPath,
      additions: match[1] === "-" ? 0 : Number(match[1]),
      removals: match[2] === "-" ? 0 : Number(match[2]),
      binary: match[1] === "-" && match[2] === "-",
    });
  }
  return files;
}

/** Working tree status letters by path, from `git status --porcelain=v1 -z`. */
function parseStatusZ(out) {
  const tokens = out.split("\0");
  const map = new Map();
  for (let i = 0; i < tokens.length; i++) {
    const token = tokens[i];
    if (token.length < 4) continue;
    const code = token.slice(0, 2);
    const path = token.slice(3);
    let origPath;
    if (code[0] === "R" || code[0] === "C") {
      origPath = tokens[++i];
    }
    map.set(path, { code, origPath });
  }
  return map;
}

function statusOf(code) {
  if (code === "??" || code[0] === "A") return "added";
  if (code.includes("D")) return "deleted";
  if (code[0] === "R" || code[0] === "C") return "renamed";
  return "modified";
}

/** Uncommitted changes in a project: tracked changes against HEAD plus untracked files. */
async function gitWorkingChanges(project) {
  const inside = await git(project, ["rev-parse", "--is-inside-work-tree"]);
  if ((inside ?? "").trim() !== "true") return { ok: false, noRepo: true };
  const branch = ((await git(project, ["rev-parse", "--abbrev-ref", "HEAD"])) ?? "").trim();
  const statusOut = await git(project, ["-c", "core.quotepath=false", "status", "--porcelain=v1", "-z", "--untracked-files=all"]);
  const statusMap = parseStatusZ(statusOut ?? "");
  const hasHead = (await git(project, ["rev-parse", "--verify", "-q", "HEAD"])) !== null;
  const numstat = hasHead ? parseNumstatZ((await git(project, ["-c", "core.quotepath=false", "diff", "--numstat", "-z", "--no-renames", "HEAD", "--"])) ?? "") : [];
  const files = new Map();
  for (const f of numstat) {
    const st = statusMap.get(f.path);
    files.set(f.path, {
      path: f.path,
      status: statusOf(st?.code ?? (f.binary ? " M" : " M")),
      additions: f.additions,
      removals: f.removals,
      binary: f.binary || undefined,
    });
  }
  // Tracked paths git status knows about that the diff did not list (mode-only changes, unborn HEAD).
  for (const [path, info] of statusMap) {
    if (files.has(path)) continue;
    if (info.code === "??") continue;
    files.set(path, { path, status: statusOf(info.code), additions: 0, removals: 0 });
  }
  // Untracked files are new: each is its whole current content.
  const untracked = ((await git(project, ["-c", "core.quotepath=false", "ls-files", "--others", "--exclude-standard", "-z"])) ?? "").split("\0").filter(Boolean);
  for (const rel of untracked) {
    if (files.has(rel)) continue;
    let additions = 0;
    let binary = false;
    try {
      const full = path.join(project, ...rel.split("/"));
      const stat = fs.statSync(full);
      if (stat.isFile() && stat.size <= MAX_UNTRACKED_COUNT_BYTES) {
        const buf = fs.readFileSync(full);
        if (buf.subarray(0, Math.min(buf.length, 8000)).includes(0)) binary = true;
        else additions = countLines(buf);
      }
    } catch {
      // The file vanished between listing and reading; it stays listed with no counts.
    }
    files.set(rel, { path: rel, status: "added", additions, removals: 0, binary: binary || undefined });
  }
  return { ok: true, branch, files: [...files.values()] };
}

/** Reads one file's two sides for the review diff. Path is workspace-relative with forward slashes. */
async function gitReviewFile(project, mode, relPath, status) {
  if (!isDir(project) || typeof relPath !== "string" || relPath === "") return { ok: false, error: "missing file" };
  const norm = relPath.replaceAll("\\", "/");
  if (norm.startsWith("/") || /^[a-zA-Z]:/.test(norm) || norm.split("/").some((part) => part === ".." || part === "")) {
    return { ok: false, error: "path is outside the project" };
  }
  const full = path.join(project, ...norm.split("/"));
  const root = path.resolve(project);
  if (!path.resolve(full).startsWith(root + path.sep) && path.resolve(full) !== root) return { ok: false, error: "path is outside the project" };
  let oldBuf = Buffer.alloc(0);
  let newBuf = Buffer.alloc(0);
  let missingNew = false;
  if (status !== "added") {
    oldBuf = (await gitBuffer(project, ["show", `HEAD:${norm}`])) ?? Buffer.alloc(0);
  }
  if (status !== "deleted") {
    try {
      const stat = fs.statSync(full);
      if (stat.isFile() && stat.size <= MAX_REVIEW_FILE_BYTES * 2) newBuf = fs.readFileSync(full);
      else if (stat.isFile()) return { ok: true, oldContent: "", newContent: "", binary: false, tooLarge: true, size: stat.size + oldBuf.length };
    } catch {
      missingNew = true;
    }
  }
  if (missingNew && status !== "deleted") {
    newBuf = Buffer.alloc(0);
  }
  const oldText = decodeText(oldBuf);
  const newText = decodeText(newBuf);
  const binary = oldText.binary || newText.binary;
  const tooLarge = oldBuf.length + newBuf.length > MAX_REVIEW_FILE_BYTES;
  if (binary || tooLarge) return { ok: true, oldContent: "", newContent: "", binary, tooLarge, size: oldBuf.length + newBuf.length };
  return { ok: true, oldContent: oldText.text, newContent: newText.text, binary: false, tooLarge: false };
}

async function gitInitialize(project) {
  if (!isDir(project)) return { ok: false, error: "not a folder" };
  const out = await git(project, ["init"]);
  return { ok: out !== null };
}

function gitExec(cwd, args, timeout = GIT_TIMEOUT_MS) {
  return new Promise((resolve) => {
    execFile("git", ["-C", cwd, "--no-optional-locks", ...args], { timeout, windowsHide: true, maxBuffer: 4 << 20 }, (err, stdout, stderr) => {
      resolve({
        ok: !err,
        stdout: String(stdout ?? ""),
        stderr: String(stderr ?? (err ? err.message : "")).trim(),
      });
    });
  });
}

async function isValidBranchName(project, name) {
  if (typeof name !== "string") return false;
  const trimmed = name.trim();
  if (!trimmed || trimmed.startsWith("-") || trimmed.length > 200) return false;
  const check = await gitExec(project, ["check-ref-format", "--branch", trimmed]);
  return check.ok;
}

function parseWorktreeList(output, project) {
  const normProject = path.resolve(project).replaceAll("\\", "/").toLowerCase();
  const blocks = output.split(/\r?\n\r?\n/);
  const out = [];
  for (const block of blocks) {
    const lines = block.split(/\r?\n/).filter(Boolean);
    let wtPath = "";
    let branch = "";
    let detached = false;
    for (const line of lines) {
      if (line.startsWith("worktree ")) wtPath = line.slice("worktree ".length).trim();
      else if (line.startsWith("branch refs/heads/")) branch = line.slice("branch refs/heads/".length).trim();
      else if (line.startsWith("branch ")) branch = line.slice("branch ".length).trim();
      else if (line === "detached") detached = true;
    }
    if (!wtPath) continue;
    const normWt = path.resolve(wtPath).replaceAll("\\", "/").toLowerCase();
    out.push({
      path: wtPath,
      branch: branch || (detached ? "HEAD" : ""),
      current: normWt === normProject,
    });
  }
  return out;
}

async function gitBranches(project) {
  if (!isDir(project)) return { ok: false, error: "not a folder" };
  const [refsRes, wtRes] = await Promise.all([
    gitExec(project, ["for-each-ref", "--format=%(HEAD)%09%(refname:short)%09%(objectname:short)", "refs/heads"]),
    gitExec(project, ["worktree", "list", "--porcelain"]),
  ]);
  if (!refsRes.ok) {
    return { ok: false, error: refsRes.stderr || "not a git repository" };
  }
  let current = "";
  const branches = [];
  for (const line of refsRes.stdout.split(/\r?\n/)) {
    if (!line.trim()) continue;
    const [head = "", name = "", commit = ""] = line.split("\t");
    if (!name) continue;
    const isCurrent = head.trim() === "*";
    if (isCurrent) current = name;
    branches.push({ name, current: isCurrent, commit });
  }
  branches.sort((a, b) => Number(b.current) - Number(a.current) || a.name.localeCompare(b.name));
  const worktrees = wtRes.ok ? parseWorktreeList(wtRes.stdout, project) : [];
  if (!current) {
    const headRes = await gitExec(project, ["rev-parse", "--abbrev-ref", "HEAD"]);
    if (headRes.ok) current = headRes.stdout.trim();
  }
  return { ok: true, current: current || "HEAD", branches, worktrees };
}

async function gitCheckout(project, branch, create = false) {
  if (!isDir(project)) return { ok: false, error: "not a folder" };
  const name = typeof branch === "string" ? branch.trim() : "";
  if (!(await isValidBranchName(project, name))) {
    return { ok: false, error: "invalid branch name" };
  }
  const args = create ? ["checkout", "-b", name] : ["checkout", name];
  const res = await gitExec(project, args, GIT_READ_TIMEOUT_MS);
  if (!res.ok) return { ok: false, error: res.stderr || "checkout failed" };
  return { ok: true, branch: name };
}

async function gitCreateWorktree(project, branch) {
  if (!isDir(project)) return { ok: false, error: "not a folder" };
  const name = typeof branch === "string" ? branch.trim() : "";
  if (!(await isValidBranchName(project, name))) {
    return { ok: false, error: "invalid branch name" };
  }
  const resolved = path.resolve(project);
  const parent = path.dirname(resolved);
  const repoName = path.basename(resolved);
  const safeBranch = name.replace(/[^a-zA-Z0-9._-]+/g, "-").replace(/^-+|-+$/g, "") || "worktree";
  const target = path.join(parent, `${repoName}-wt-${safeBranch}`);
  const exists = await gitExec(project, ["show-ref", "--verify", "--quiet", `refs/heads/${name}`]);
  const args = exists.ok ? ["worktree", "add", target, name] : ["worktree", "add", "-b", name, target];
  const res = await gitExec(project, args, GIT_READ_TIMEOUT_MS);
  if (!res.ok) return { ok: false, error: res.stderr || "failed to create worktree" };
  return { ok: true, path: target, branch: name };
}

function safeRepoRelPath(relPath) {
  if (typeof relPath !== "string") return "";
  const cleaned = relPath.replaceAll("\\", "/").replace(/^\/+/, "").trim();
  if (!cleaned || cleaned.includes("\0")) return "";
  const norm = path.posix.normalize(cleaned);
  if (!norm || norm === "." || norm.startsWith("../") || norm === "..") return "";
  return norm;
}

async function gitRevertFile(project, relPath) {
  if (!isDir(project)) return { ok: false, error: "not a folder" };
  const safe = safeRepoRelPath(relPath);
  if (!safe) return { ok: false, error: "invalid file path" };
  const tracked = await gitExec(project, ["ls-files", "--error-unmatch", "--", safe]);
  if (tracked.ok) {
    const res = await gitExec(project, ["checkout", "--", safe], GIT_READ_TIMEOUT_MS);
    if (!res.ok) return { ok: false, error: res.stderr || "revert failed" };
    return { ok: true };
  }
  const cleanRes = await gitExec(project, ["clean", "-f", "--", safe], GIT_READ_TIMEOUT_MS);
  if (!cleanRes.ok) return { ok: false, error: cleanRes.stderr || "clean failed" };
  return { ok: true };
}

async function gitCommit(project, message) {
  if (!isDir(project)) return { ok: false, error: "not a folder" };
  const msg = typeof message === "string" ? message.trim() : "";
  if (!msg) return { ok: false, error: "commit message is empty" };
  const addRes = await gitExec(project, ["add", "-A"], GIT_READ_TIMEOUT_MS);
  if (!addRes.ok) return { ok: false, error: addRes.stderr || "git add failed" };
  const commitRes = await gitExec(project, ["commit", "-m", msg], GIT_READ_TIMEOUT_MS);
  if (!commitRes.ok) return { ok: false, error: commitRes.stderr || commitRes.stdout || "commit failed" };
  const hashRes = await gitExec(project, ["rev-parse", "--short", "HEAD"]);
  return { ok: true, hash: hashRes.ok ? hashRes.stdout.trim() : "" };
}

const favicons = new Map();

/** Pages may not reach the web, so favicons come through here, size-limited. */
async function favicon(host) {
  if (typeof host !== "string" || !/^[a-z0-9.-]{1,253}$/i.test(host)) return "";
  if (favicons.has(host)) return favicons.get(host);
  let icon = "";
  try {
    // Never fetch from inside the user's network on a page's say-so.
    if (!(await publicHost(host))) {
      favicons.set(host, "");
      return "";
    }
    const res = await net.fetch(`https://${host}/favicon.ico`, { signal: AbortSignal.timeout(FAVICON_TIMEOUT_MS), credentials: "omit", redirect: "manual" });
    const type = (res.headers.get("content-type") ?? "").split(";")[0].trim();
    if (res.ok && /^image\/(x-icon|vnd\.microsoft\.icon|png|jpeg|gif|webp)$/.test(type)) {
      const data = Buffer.from(await res.arrayBuffer());
      if (data.length > 0 && data.length <= MAX_FAVICON_BYTES) icon = `data:${type};base64,${data.toString("base64")}`;
    }
  } catch {
    // The letter stands in.
  }
  favicons.set(host, icon);
  return icon;
}

/** @param {{origin: () => string, version: () => string, moveToProject: (win: BrowserWindow, p: string) => BrowserWindow}} ctx */
const MAX_SAVE_CHARS = 8 * 1024 * 1024;
const MAX_IMPORT_FILE_BYTES = 32 * 1024 * 1024;

function register(ctx) {
  const trusted = (event) => {
    try {
      return new URL(event.senderFrame.url).origin === ctx.origin();
    } catch {
      return false;
    }
  };
  const handle = (channel, fn) => {
    ipcMain.handle(channel, (event, ...args) => {
      if (!trusted(event)) throw new Error("refused");
      return fn(event, ...args);
    });
  };
  ipcMain.on("atlas:renderer-ready", (event) => {
    if (!trusted(event)) return;
    const win = BrowserWindow.fromWebContents(event.sender);
    if (win) ctx.rendererReady?.(win);
  });

  // Read before first paint, so the page never flashes the wrong theme.
  ipcMain.on("atlas:boot", (event) => {
    if (!trusted(event)) {
      event.returnValue = null;
      return;
    }
    const p = prefs.load();
    event.returnValue = { theme: p.theme, dark: nativeTheme.shouldUseDarkColors, motion: p.motion, ui: p.ui };
  });

  handle("atlas:app-info", () => ({
    version: app.getVersion(),
    core: ctx.version(),
    platform: process.platform,
    packaged: app.isPackaged,
    electron: process.versions.electron,
    userData: app.getPath("userData"),
    logs: path.join(app.getPath("userData"), "startup.log"),
  }));
  handle("atlas:theme-set", (_e, theme) => {
    if (prefs.setTheme(theme)) nativeTheme.themeSource = theme;
  });
  handle("atlas:motion-set", (_e, motion) => {
    prefs.setMotion(motion);
  });
  handle("atlas:ui-set", (_e, key, value) => prefs.setUI(key, value));
  handle("atlas:git-status", (_e, project) => gitStatus(project));
  handle("atlas:git-review", (_e, project, source) => (source === "git" || source == null ? gitWorkingChanges(project) : Promise.resolve({ ok: false, error: "unknown review source" })));
  handle("atlas:git-file", (_e, project, source, relPath, status) =>
    source === "git" || source == null ? gitReviewFile(project, source, relPath, status) : Promise.resolve({ ok: false, error: "unknown review source" }),
  );
  handle("atlas:git-init", (_e, project) => gitInitialize(project));
  handle("atlas:git-branches", (_e, project) => gitBranches(project));
  handle("atlas:git-checkout", (_e, project, branch, create) => gitCheckout(project, branch, create === true));
  handle("atlas:git-worktree-add", (_e, project, branch) => gitCreateWorktree(project, branch));
  handle("atlas:git-revert-file", (_e, project, relPath) => gitRevertFile(project, relPath));
  handle("atlas:git-commit", (_e, project, message) => gitCommit(project, message));
  handle("atlas:favicon", (_e, host) => favicon(host));
  handle("atlas:notify", (event, note) => {
    if (!Notification.isSupported() || typeof note !== "object" || note === null) return;
    const win = BrowserWindow.fromWebContents(event.sender);
    const shown = new Notification({ title: String(note.title).slice(0, 120), body: String(note.body).slice(0, 240), silent: note.silent === true });
    shown.on("click", () => {
      if (!win || win.isDestroyed()) return;
      if (win.isMinimized()) win.restore();
      win.show();
      win.focus();
      win.webContents.send("atlas:open-session", String(note.session));
    });
    shown.show();
  });
  handle("atlas:badge", (event, count, image) => {
    const win = BrowserWindow.fromWebContents(event.sender);
    if (!win) return;
    const valid = count > 0 && typeof image === "string" && image.length < MAX_BADGE_URL && image.startsWith("data:image/png;base64,");
    win.setOverlayIcon(valid ? nativeImage.createFromDataURL(image) : null, valid ? `${count}` : "");
    if (valid && !win.isFocused()) win.flashFrame(true);
  });
  handle("atlas:pick-folder", async (event) => {
    const win = BrowserWindow.fromWebContents(event.sender);
    const result = await dialog.showOpenDialog(win, { properties: ["openDirectory", "createDirectory"] });
    return result.canceled ? "" : (result.filePaths[0] ?? "");
  });
  // Reads a text file the person chose (a chat export to import). The file is
  // never written and its size is bounded before it is read into memory.
  handle("atlas:pick-file", async (event, options) => {
    const win = BrowserWindow.fromWebContents(event.sender);
    const opts = typeof options === "object" && options !== null ? options : {};
    const title = typeof opts.title === "string" ? opts.title.slice(0, 120) : "Choose a file";
    const extensions = Array.isArray(opts.extensions)
      ? opts.extensions.filter((x) => typeof x === "string" && /^[a-z0-9]+$/i.test(x)).slice(0, 10)
      : [];
    const result = await dialog.showOpenDialog(win, {
      title,
      properties: ["openFile"],
      filters: extensions.length > 0 ? [{ name: extensions.join(", ").toUpperCase(), extensions }] : undefined,
    });
    if (result.canceled || !result.filePaths[0]) return null;
    const file = result.filePaths[0];
    try {
      const stat = await fs.promises.stat(file);
      if (!stat.isFile()) return null;
      if (stat.size > MAX_IMPORT_FILE_BYTES) return { error: "too-big" };
      const content = await fs.promises.readFile(file, "utf8");
      return { name: path.basename(file), content };
    } catch {
      return { error: "unreadable" };
    }
  });
  handle("atlas:open-project", (event, project) => {
    if (!isDir(project)) return false;
    const sender = BrowserWindow.fromWebContents(event.sender);
    if (!sender) return false;
    const shown = ctx.moveToProject(sender, project);
    // A window with no project hands over to the one already showing it.
    if (shown !== sender && !new URL(event.senderFrame.url).searchParams.get("project")) sender.close();
    return true;
  });
  // One browser and one set of terminals per window, made on first use and
  // closed with the window.
  const hosts = new WeakMap();
  const lang = () => (prefs.load().ui.lang === "tr" || (prefs.load().ui.lang !== "en" && app.getLocale().startsWith("tr")) ? "tr" : "en");
  const broadcast = (channel, payload) => {
    for (const w of BrowserWindow.getAllWindows()) if (!w.isDestroyed()) w.webContents.send(channel, payload);
  };
  /** A tab opened for the extension APIs: made here, shown by the window that was in front. */
  const openUrl = (url) => {
    const win = BrowserWindow.getFocusedWindow() ?? BrowserWindow.getAllWindows()[0];
    const host = win && hosts.get(win)?.browser;
    if (!win || !host || !webUrl(url)) return null;
    // The renderer makes the tab and its <webview>; the guest comes back through the gate.
    const tab = `x${crypto.randomUUID()}`;
    const guest = host.expectGuest(tab);
    win.webContents.send("atlas:browser-popup", { from: "", url, id: tab });
    return guest.then((wc) => [wc, win]);
  };
  const services = browserIpc.createServices({ lang, openUrl, broadcast });
  servicesRef = services;
  const hostForWindow = (win) => {
    let host = hosts.get(win);
    if (!host) {
      host = { browser: new BrowserHost(win, { lang }, services), terminal: new TerminalHost(win) };
      hosts.set(win, host);
      wireHost(win, host);
    }
    return host;
  };
  const wireHost = (win, host) => {
    {
      hosts.set(win, host);
      const reset = () => {
        host.browser.destroy();
        host.terminal.destroy();
      };
      win.once("closed", reset);
      // A new page (another project, a reload) must not keep guests of the old.
      win.webContents.on("did-start-navigation", (details) => {
        if (details.isMainFrame && !details.isSameDocument) {
          reset();
          webviewGate().forget(win.webContents);
        }
      });
    }
  };
  const hostsOf = (event) => {
    const win = BrowserWindow.fromWebContents(event.sender);
    if (!win) throw new Error("no window");
    return hostForWindow(win);
  };
  browserIpc.register({ handle, hostsOf, peek: (win) => hosts.get(win), services, lang });
  services.extensions.init().catch(() => {});
  const id = (value) => (typeof value === "string" ? value : "");
  handle("atlas:panel-set", (_e, key, value) => prefs.setPanel(key, value));
  handle("atlas:recent-set", (_e, list) => prefs.mergeRecent(list));
  // The page of a tab is a <webview> of the app's own page. The app announces
  // it, then reports which guest it became; webview-gate.cjs decides both.
  const appWindow = (e) => e.sender.getType() === "window" && BrowserWindow.fromWebContents(e.sender) !== null;
  handle("atlas:browser-expect", (e, tab) => appWindow(e) && webviewGate().expect(e.sender, id(tab)));
  handle("atlas:browser-attach", (e, tab, contentsId, url) => {
    if (!appWindow(e)) return null;
    const guest = webviewGate().claim(e.sender, id(tab), contentsId);
    const host = hostsOf(e).browser;
    const state = guest ? host.adopt(id(tab), guest) : null;
    // The page's first address is loaded here, after every guard is in place.
    if (state && typeof url === "string" && url) host.navigate(id(tab), url);
    return state ? host.state(id(tab)) : null;
  });
  handle("atlas:browser-navigate", (e, tab, url) => hostsOf(e).browser.navigate(id(tab), String(url ?? "")));
  handle("atlas:browser-back", (e, tab) => hostsOf(e).browser.back(id(tab)));
  handle("atlas:browser-forward", (e, tab) => hostsOf(e).browser.forward(id(tab)));
  handle("atlas:browser-reload", (e, tab) => hostsOf(e).browser.reload(id(tab)));
  handle("atlas:browser-stop", (e, tab) => hostsOf(e).browser.stop(id(tab)));
  handle("atlas:browser-close", (e, tab) => hostsOf(e).browser.close(id(tab)));
  handle("atlas:browser-url", (e, tab) => hostsOf(e).browser.state(id(tab)));
  handle("atlas:terminal-create", (e, opts) => {
    if (typeof opts !== "object" || opts === null || !isDir(opts.cwd)) return { ok: false, error: "bad folder" };
    return hostsOf(e).terminal.create(opts);
  });
  handle("atlas:terminal-write", (e, tab, data) => hostsOf(e).terminal.write(id(tab), data));
  handle("atlas:terminal-resize", (e, tab, cols, rows) => hostsOf(e).terminal.resize(id(tab), cols, rows));
  handle("atlas:terminal-kill", (e, tab) => hostsOf(e).terminal.kill(id(tab)));
  handle("atlas:open-external", (_e, url) => openExternal(String(url)));
  // Saves a piece of text the person asked to keep (a code block). The person
  // picks the place in a save dialog; nothing is written without that.
  handle("atlas:save-text", async (event, name, text) => {
    if (typeof text !== "string" || text.length > MAX_SAVE_CHARS) return "";
    const win = BrowserWindow.fromWebContents(event.sender);
    const file = path.basename(String(name || "snippet.txt")).replace(/[<>:"/\\|?*\u0000-\u001f]/g, "_").slice(0, 120) || "snippet.txt";
    const result = await dialog.showSaveDialog(win, { defaultPath: path.join(app.getPath("downloads"), file) });
    if (result.canceled || !result.filePath) return "";
    await fs.promises.writeFile(result.filePath, text, "utf8");
    return result.filePath;
  });
  // Saves an export of a design (design-export.cjs); the person picks the place.
  handle("atlas:design-export", (event, name, format, payload) => exportDesign(BrowserWindow.fromWebContents(event.sender), name, format, payload));
  handle("atlas:reveal", (_e, target) => {
    if (typeof target === "string" && path.isAbsolute(target)) shell.showItemInFolder(target);
  });
}

function shutdown() {
  if (servicesRef) browserIpc.flushAll(servicesRef);
}
module.exports = { register, shutdown };
