import { test, expect } from '@playwright/test';

import { openPage, sendAndWaitForModelText } from './helpers';

// Deterministic suite: the harness server runs the scripted fake session
// (LIVEAGENT_E2E_FAKE=1, set by playwright.config.ts webServer) — no real
// model, network, or API keys. Tests use text only (no microphone/audio),
// mirroring the ws bridge protocol: {"text": ...} in, transcription
// frames out.

test.describe('LiveAgent browser bridge', () => {
  test.beforeEach(async ({ page }) => {
    await openPage(page);
  });

  test('page loads connected with empty transcript', async ({ page }) => {
    await expect(page.locator('h1')).toContainText('LiveAgent E2E');
    await expect(page.locator('#status')).toContainText('Connected');
    await expect(page.locator('.transcript-entry')).toHaveCount(0);
  });

  test('text frame is echoed back as model transcription', async ({ page }) => {
    await sendAndWaitForModelText(page, 'hello', 'echo: hello');

    await expect(page.locator('.transcript-entry.who-input .text').last()).toContainText(
      'hello',
    );
  });

  test('ping triggers tool call and model speaks the tool response', async ({ page }) => {
    await sendAndWaitForModelText(page, 'ping', 'got:ping');
  });
});
