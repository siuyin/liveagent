// Builds the e2e harness server binary into e2e/.bin/ using the project's
// docker Go toolchain. Invoked by the webServer entry in
// playwright.config.ts before exec'ing the binary (Playwright starts
// webServer before globalSetup, so the build cannot live there).
import { execFileSync } from 'node:child_process';
import { mkdirSync } from 'node:fs';
import * as os from 'node:os';
import * as path from 'node:path';
import { fileURLToPath } from 'node:url';

const e2eDir = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(e2eDir, '..');
const binDir = path.join(e2eDir, '.bin');
const binPath = path.join(binDir, 'liveagent-e2e-host');

mkdirSync(binDir, { recursive: true });

const home = os.homedir();
const workdir = '/h' + repoRoot.slice(home.length);
const outPath = `${workdir}/e2e/.bin/liveagent-e2e-host`;
const buildCmd =
  `GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -o ${outPath} ./e2e/server/`;

execFileSync('docker', ['exec', '-w', workdir, 'nvim', 'bash', '-lc', buildCmd], {
  stdio: 'inherit',
});

console.log(`built ${binPath}`);
