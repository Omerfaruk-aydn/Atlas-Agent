'use strict';

const assert = require('assert').strict;
const path = require('path');
const { installStartMenuShortcut, SCRIPT } = require('./shortcut');

let warnings = [];
let spawns = [];
let mkdirs = [];
const env = {
  APPDATA: path.join('C:', 'Users', 'test', 'AppData', 'Roaming'),
  SystemRoot: path.join('C:', 'Windows'),
};
const fixture = {
  platform: 'win32',
  env,
  fs: {
    existsSync: (file) => file.endsWith('Atlas.exe'),
    mkdirSync: (dir, opts) => mkdirs.push([dir, opts]),
  },
  spawn: (cmd, args, opts) => {
    spawns.push({ cmd, args, opts });
    return { status: 0 };
  },
  log: { log: () => {}, warn: (message) => warnings.push(message) },
};

const appDir = path.join('C:', 'npm-global', 'node_modules', '@atlas-coder', 'atlas-agent', 'bin', 'app');
const programs = path.join(env.APPDATA, 'Microsoft', 'Windows', 'Start Menu', 'Programs');

// A non-Windows install never touches shortcuts.
assert.equal(installStartMenuShortcut(appDir, { ...fixture, platform: 'linux' }), '');
assert.equal(spawns.length, 0);

// A missing Atlas.exe is reported without spawning PowerShell.
assert.equal(installStartMenuShortcut(appDir, { ...fixture, fs: { existsSync: () => false, mkdirSync: () => {} } }), '');
assert.equal(spawns.length, 0);

// The shortcut is repointed at the installed app, not whatever path it had.
const link = installStartMenuShortcut(appDir, fixture);
assert.equal(link, path.join(programs, 'Atlas.lnk'));
assert.equal(spawns.length, 1);
assert.equal(spawns[0].cmd, path.join(env.SystemRoot, 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe'));
assert.equal(spawns[0].opts.env.ATLAS_SHORTCUT_LINK, link);
assert.equal(spawns[0].opts.env.ATLAS_SHORTCUT_TARGET, path.join(appDir, 'Atlas.exe'));
assert.equal(spawns[0].opts.windowsHide, true);
assert.equal(mkdirs.length, 1);
assert.equal(mkdirs[0][0], programs);
assert.ok(SCRIPT.includes('$sc.TargetPath = $env:ATLAS_SHORTCUT_TARGET'));
assert.ok(SCRIPT.includes('$sc.Arguments = \'\''), 'a stale shortcut must not keep old arguments');
assert.ok(SCRIPT.includes('$sc.WorkingDirectory = Split-Path -Parent $env:ATLAS_SHORTCUT_TARGET'));
assert.equal(warnings.length, 0);

// Shortcut failures never fail the install; they only warn.
const failed = installStartMenuShortcut(appDir, {
  ...fixture,
  spawn: () => ({ status: 1 }),
});
assert.equal(failed, '');
assert.equal(warnings.length, 1);
assert.match(warnings[0], /Start Menu shortcut/);

// An install explicitly skipping shortcuts leaves the existing one alone.
spawns = [];
assert.equal(installStartMenuShortcut(appDir, { ...fixture, env: { ...env, ATLAS_AGENT_SKIP_SHORTCUT: '1' } }), '');
assert.equal(spawns.length, 0);

console.log('Windows Start Menu shortcut checks passed.');
