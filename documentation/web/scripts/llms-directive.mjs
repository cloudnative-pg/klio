// Adds an llms.txt pointer below the title of every markdown page generated
// by docusaurus-plugin-llms, so agents reading one page find the full index.
// Runs as the npm `postbuild` script: Docusaurus runs plugins' postBuild
// hooks concurrently, so a plugin could not reliably run after llms.txt.
import {existsSync} from 'node:fs';
import {readdir, readFile, writeFile} from 'node:fs/promises';
import {join, sep} from 'node:path';

const buildDir = process.argv[2] ?? 'build';
const siteUrl = 'https://cloudnative-pg.github.io/klio';

// Each docs version has its own index: the latest release at the root, the
// others under their first path segment (`next/`, `<version>/`).
function directiveFor(entry) {
  const version = entry.split(sep)[0];
  const prefix = existsSync(join(buildDir, version, 'llms.txt'))
    ? `/${version}`
    : '';
  return (
    '> For the complete documentation index, see ' +
    `[llms.txt](${siteUrl}${prefix}/llms.txt).`
  );
}

let count = 0;
for (const entry of await readdir(buildDir, {recursive: true})) {
  if (!entry.endsWith('.md')) continue;
  const file = join(buildDir, entry);
  const directive = directiveFor(entry);
  const content = await readFile(file, 'utf8');
  if (content.includes(directive)) continue;
  const lines = content.split('\n');
  // Keep the H1 title first, as llms.txt-aware tools expect.
  const at = lines[0].startsWith('# ') ? 1 : 0;
  lines.splice(at, 0, ...(at ? [''] : []), directive, ...(at ? [] : ['']));
  await writeFile(file, lines.join('\n'));
  count++;
}
console.log(`llms-directive: updated ${count} markdown files`);
