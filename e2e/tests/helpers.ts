import { expect, type Page } from '@playwright/test';

// Opens the harness page and waits until its WebSocket is connected
// (the page sets #status to "Connected" on socket open).
export async function openPage(page: Page): Promise<void> {
  await page.goto('/', { waitUntil: 'domcontentloaded' });
  await expect(page.locator('h1')).toBeVisible();
  await expect(page.locator('#status')).toContainText('Connected', { timeout: 10000 });
}

export async function sendText(page: Page, text: string): Promise<void> {
  await page.fill('#textFallback', text);
  await page.press('#textFallback', 'Enter');
}

export function modelEntries(page: Page) {
  return page.locator('.transcript-entry.who-model');
}

// Sends a message, then waits until a new model transcript entry appears
// (i.e. its turn — including any tool call — has completed) and contains
// the expected text. No fixed sleeps.
export async function sendAndWaitForModelText(
  page: Page,
  text: string,
  want: string,
): Promise<void> {
  const before = await modelEntries(page).count();
  await sendText(page, text);
  await expect
    .poll(async () => modelEntries(page).count(), { timeout: 15000 })
    .toBeGreaterThan(before);
  await expect(modelEntries(page).last()).toContainText(want);
}
