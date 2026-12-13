import * as path from 'node:path';

// Shared constants for the deterministic E2E setup.
export const E2E_DIR = path.dirname(__filename);
export const REPO_ROOT = path.resolve(E2E_DIR, '..');

export const APP_PORT = 18080;
export const APP_URL = `http://localhost:${APP_PORT}`;

export const SERVER_BIN = path.join(E2E_DIR, '.bin', 'liveagent-e2e-host');
