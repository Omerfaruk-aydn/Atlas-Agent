'use strict';

const fs = require('fs');
const path = require('path');
const { spawnSync } = require('child_process');

const SHORTCUT_NAME = 'Atlas.lnk';

// PowerShell script kept here so the test can assert the properties it sets.
const SCRIPT = [
  "$ErrorActionPreference = 'Stop'",
  '$shell = New-Object -ComObject WScript.Shell',
  '$sc = $shell.CreateShortcut($env:ATLAS_SHORTCUT_LINK)',
  '$sc.TargetPath = $env:ATLAS_SHORTCUT_TARGET',
  '$sc.Arguments = \'\'',
  '$sc.WorkingDirectory = Split-Path -Parent $env:ATLAS_SHORTCUT_TARGET',
  "$sc.IconLocation = $env:ATLAS_SHORTCUT_TARGET + ',0'",
  "$sc.Description = 'Atlas'",
  '$sc.Save()',
].join('; ');

/**
 * Installs or refreshes the Start Menu shortcut for the freshly unpacked
 * desktop app. An existing shortcut from an older or source build must be
 * repointed here, otherwise clicking Atlas keeps starting that stale build
 * (and its mismatched core) forever.
 *
 * @param {string} appDir the unpacked app directory holding Atlas.exe
 * @param {object} [options]
 * @returns {string} the shortcut path, or "" when it was not created
 */
function installStartMenuShortcut(appDir, options = {}) {
  const platform = options.platform || process.platform;
  const env = options.env || process.env;
  const files = options.fs || fs;
  const spawn = options.spawn || spawnSync;
  const log = options.log || console;
  if (platform !== 'win32') return '';
  if (env.ATLAS_AGENT_SKIP_SHORTCUT === '1' || !env.APPDATA) return '';
  const target = path.join(appDir, 'Atlas.exe');
  if (!files.existsSync(target)) return '';
  const programs = path.join(env.APPDATA, 'Microsoft', 'Windows', 'Start Menu', 'Programs');
  const link = path.join(programs, SHORTCUT_NAME);
  const powershell = env.SystemRoot
    ? path.join(env.SystemRoot, 'System32', 'WindowsPowerShell', 'v1.0', 'powershell.exe')
    : 'powershell.exe';
  try {
    files.mkdirSync(programs, { recursive: true });
    const result = spawn(powershell, [
      '-NoProfile',
      '-NonInteractive',
      '-ExecutionPolicy',
      'Bypass',
      '-Command',
      SCRIPT,
    ], {
      env: { ...env, ATLAS_SHORTCUT_LINK: link, ATLAS_SHORTCUT_TARGET: target },
      stdio: 'ignore',
      windowsHide: true,
      shell: false,
    });
    if (result.error || result.status !== 0) {
      throw result.error || new Error(`exit status ${result.status}`);
    }
    log.log('Atlas Agent postinstall: Start Menu shortcut now opens the installed app.');
    return link;
  } catch (err) {
    log.warn('Atlas Agent postinstall: could not update the Start Menu shortcut: ' + err.message);
    return '';
  }
}

module.exports = { installStartMenuShortcut, SCRIPT };
