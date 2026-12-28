import { test } from 'node:test';
import assert from 'node:assert/strict';
import { mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const cli = fileURLToPath(new URL('./capture.mjs', import.meta.url));
test('rejects invalid dimensions before creating output', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'atlas-cli-test-'));
  try {
    const result = spawnSync(process.execPath, [cli, '--out', join(dir, 'result'), '--width', '1279'], { encoding: 'utf8' });
    assert.notEqual(result.status, 0); assert.match(result.stderr, /Usage:/);
  } finally { await rm(dir, { recursive: true, force: true }); }
});
test('refuses an existing output directory without touching it', async () => {
  const dir = await mkdtemp(join(tmpdir(), 'atlas-cli-test-'));
  try {
    const sentinel = join(dir, 'sentinel'); await writeFile(sentinel, 'keep');
    const result = spawnSync(process.execPath, [cli, '--out', dir], { encoding: 'utf8' });
    assert.notEqual(result.status, 0); assert.equal(await readFile(sentinel, 'utf8'), 'keep');
  } finally { await rm(dir, { recursive: true, force: true }); }
});
