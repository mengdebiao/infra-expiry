import assert from 'node:assert/strict';
import { mkdtemp, mkdir, readFile, rm, stat, utimes, writeFile } from 'node:fs/promises';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { spawnSync } from 'node:child_process';
import { gunzipSync } from 'node:zlib';
import { test } from 'node:test';

const script = new URL('./precompress.mjs', import.meta.url);

test('build precompression round-trips text assets and produces deterministic bytes', async () => {
  const directory = await mkdtemp(join(tmpdir(), 'web-precompress-'));
  try {
    await mkdir(join(directory, 'assets'));
    const source = '<html>repeated asset content</html>'.repeat(100);
    const file = join(directory, 'assets', 'app-Ab12_cdE.js');
    await writeFile(file, source);
    await writeFile(join(directory, 'index.html'), source);
    await writeFile(join(directory, 'assets', 'styles.css'), '.item{color:blue}'.repeat(100));
    await writeFile(join(directory, 'logo.png'), Buffer.alloc(1024));
    await writeFile(join(directory, 'theme.js'), 'tiny');
    await writeFile(join(directory, 'theme.js.gz'), 'stale compressed content');

    let result = spawnSync(process.execPath, [script.pathname, directory], { encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
    const compressed = await readFile(`${file}.gz`);
    assert.equal(gunzipSync(compressed).toString(), source);
    assert.ok(compressed.length < Buffer.byteLength(source));
    assert.equal(compressed.readUInt32LE(4), 0, 'gzip timestamp must be deterministic');
    assert.ok((await stat(join(directory, 'index.html.gz'))).size > 0);
    assert.ok((await stat(join(directory, 'assets', 'styles.css.gz'))).size > 0);
    await assert.rejects(stat(join(directory, 'logo.png.gz')), { code: 'ENOENT' });
    await assert.rejects(stat(join(directory, 'theme.js.gz')), { code: 'ENOENT' });
    await assert.rejects(stat(`${file}.gz.gz`), { code: 'ENOENT' });

    await utimes(file, new Date('2020-01-01'), new Date('2020-01-01'));
    result = spawnSync(process.execPath, [script.pathname, directory], { encoding: 'utf8' });
    assert.equal(result.status, 0, result.stderr);
    assert.deepEqual(await readFile(`${file}.gz`), compressed);
  } finally {
    await rm(directory, { recursive: true, force: true });
  }
});
