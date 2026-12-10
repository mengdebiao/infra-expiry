import { readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { extname, join, resolve } from 'node:path';
import { gzipSync } from 'node:zlib';

const directory = resolve(process.argv[2] ?? 'dist');
const compressible = new Set(['.html', '.js', '.css', '.json', '.svg', '.txt', '.xml', '.webmanifest']);

async function precompress(directory) {
  const entries = await readdir(directory, { withFileTypes: true });
  for (const entry of entries.sort((a, b) => a.name.localeCompare(b.name))) {
    const file = join(directory, entry.name);
    if (entry.isDirectory()) {
      await precompress(file);
    } else if (entry.isFile() && compressible.has(extname(entry.name))) {
      const original = await readFile(file);
      // Node emits a zero timestamp and does not include the source filename.
      const compressed = gzipSync(original, { level: 9 });
      if (compressed.length < original.length) {
        await writeFile(`${file}.gz`, compressed);
      } else {
        await rm(`${file}.gz`, { force: true });
      }
    }
  }
}

await precompress(directory);
