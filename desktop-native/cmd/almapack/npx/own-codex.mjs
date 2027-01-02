// Runs the Codex adapter on the Codex this computer already has. Installed
// whole, the adapter brings a Codex of its own: about 180 MB to download
// before the first answer, next to the copy the person uses. Alma starts this
// with `npx --omit=optional --package=@agentclientprotocol/codex-acp node
// own-codex.mjs` and CODEX_PATH (server-go/internal/acpsession/ownnpx.go).
import { spawn, spawnSync } from 'node:child_process';
import { existsSync, readFileSync } from 'node:fs';
import { delimiter, dirname, join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';

const PACKAGE = '@agentclientprotocol/codex-acp';

// npm hands its flags on to what it runs: left in, every `npm install` Codex
// does in a project would skip the optional packages and use this cache.
for (const key of Object.keys(process.env)) {
    if (/^npm_config_(omit|cache|package|yes)$/i.test(key)) delete process.env[key];
}

const parts = version => (/(\d+)\.(\d+)\.(\d+)/.exec(version) ?? []).slice(1).map(Number);

/** Whether `found` is at least `wanted`, both "1.2.3" somewhere in a text. */
function atLeast(found, wanted) {
    const a = parts(found);
    const b = parts(wanted);
    if (a.length === 0) return false;
    for (let i = 0; i < b.length; i++) {
        if (a[i] !== b[i]) return a[i] > b[i];
    }
    return true;
}

/** What the Codex on this computer calls itself, "" when it doesn't run. */
function codexVersion(codex) {
    const options = { encoding: 'utf8', timeout: 20_000, windowsHide: true };
    const run = /\.(cmd|bat)$/i.test(codex)
        ? spawnSync(`"${codex}" --version`, { ...options, shell: true })
        : spawnSync(codex, ['--version'], options);
    return run.status === 0 ? run.stdout : '';
}

/** The adapter with its own Codex, for a Codex here that is too old. */
function runWhole() {
    const env = { ...process.env };
    delete env.CODEX_PATH;
    if (env.ALMA_NPX_CACHE) env.npm_config_cache = env.ALMA_NPX_CACHE;
    const npx = join(dirname(fileURLToPath(import.meta.url)), 'node_modules', 'npm', 'bin', 'npx-cli.js');
    const child = spawn(process.execPath, [npx, '-y', `${PACKAGE}@latest`, ...process.argv.slice(2)], {
        env,
        stdio: 'inherit',
        windowsHide: true,
    });
    for (const signal of ['SIGINT', 'SIGTERM', 'SIGHUP']) process.on(signal, () => child.kill(signal));
    child.on('error', error => {
        console.error(error.message);
        process.exit(1);
    });
    child.on('exit', code => process.exit(code ?? 1));
}

// On Windows Alma put this folder first on PATH, for the `node` npx starts
// this with (ownnpx.go). Codex's own commands find the person's Node again.
if (process.platform === 'win32') {
    const own = dirname(fileURLToPath(import.meta.url)).toLowerCase();
    const dirs = (process.env.PATH ?? '').split(delimiter);
    const at = dirs.findIndex(dir => dir.toLowerCase() === own);
    if (at >= 0) dirs.splice(at, 1);
    process.env.PATH = dirs.join(delimiter);
}

// npx puts the .bin folder of what it installed first on PATH.
const root = (process.env.PATH ?? process.env.Path ?? '')
    .split(delimiter)
    .map(dir => join(dir, '..', ...PACKAGE.split('/')))
    .find(dir => existsSync(join(dir, 'dist', 'index.js')));

const wanted = root ? (JSON.parse(readFileSync(join(root, 'package.json'), 'utf8')).minimumCodexVersion ?? '0') : '';
if (root && atLeast(codexVersion(process.env.CODEX_PATH ?? ''), String(wanted))) {
    const entry = join(root, 'dist', 'index.js');
    process.argv[1] = entry;
    await import(pathToFileURL(entry).href);
} else {
    runWhole();
}
