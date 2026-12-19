import { test, expect, type Page } from '@playwright/test';

const cell = (page: Page, n: number) => page.locator(`#board [data-cell="${n}"]`);

test('share panel: copy link, then it disappears when the opponent joins', async ({ browser, baseURL }) => {
  const xCtx = await browser.newContext({ permissions: ['clipboard-read', 'clipboard-write'] });
  const oCtx = await browser.newContext();
  const x = await xCtx.newPage();
  const o = await oCtx.newPage();

  await x.goto('/');
  await x.locator('#new-game').click();
  await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
  const gameURL = x.url();
  const id = gameURL.split('/').pop()!;

  // Exactly one element per id, and the panel shows code + link.
  await expect(x.locator('#game-id')).toHaveText(id);
  await expect(x.locator('#share-link')).toHaveAttribute('href', gameURL);
  await expect(x.locator('#share-link')).toHaveText(gameURL);
  await expect(x.locator('.share-panel')).not.toContainText('Game code');
  expect(gameURL.startsWith(baseURL!)).toBe(true);

  await x.locator('#copy-link').click();
  await expect(x.locator('#copy-status')).toHaveText('Copied!');
  expect(await x.evaluate(() => navigator.clipboard.readText())).toBe(gameURL);
  await expect(x.locator('#copy-status')).toHaveText('', { timeout: 5000 }); // feedback fades

  // Connection indicator is hidden while the websocket is up.
  await expect(x.locator('#connection')).toBeHidden();

  // O joins: the panel goes away on X's page without a reload.
  await expect(x.locator('.share-panel')).toBeVisible();
  await o.goto(gameURL);
  await expect(o.locator('.share-panel')).toHaveCount(0);
  await expect(x.locator('#opponent')).toHaveText('Opponent joined');
  await expect(x.locator('.share-panel')).toHaveCount(0);
  await expect(x.locator('#copy-link')).toHaveCount(0);

  await Promise.all([xCtx.close(), oCtx.close()]);
});

test('only the newly placed mark animates', async ({ browser }) => {
  const xCtx = await browser.newContext();
  const oCtx = await browser.newContext();
  const x = await xCtx.newPage();
  const o = await oCtx.newPage();

  await x.goto('/');
  await x.locator('#new-game').click();
  await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
  await o.goto(x.url());
  await expect(x.locator('#opponent')).toHaveText('Opponent joined');

  await cell(x, 4).click();
  await expect(cell(x, 4)).toHaveText('X');
  await expect(cell(o, 4)).toHaveText('X');
  await expect(cell(x, 4)).toHaveClass(/\bplaced\b/);
  await expect(cell(o, 4)).toHaveClass(/\bplaced\b/);
  await x.waitForTimeout(600); // beyond the duplicate-swap window

  await cell(o, 0).click();
  await expect(cell(o, 0)).toHaveClass(/\bplaced\b/);
  await expect(cell(x, 0)).toHaveClass(/\bplaced\b/);
  // The older mark must not pop again, on either side.
  await expect(cell(x, 4)).not.toHaveClass(/\bplaced\b/);
  await expect(cell(o, 4)).not.toHaveClass(/\bplaced\b/);
  await expect(x.locator('#board .cell.placed')).toHaveCount(1);

  // Empty cells never animate.
  await expect(o.locator('#board .cell:empty.placed')).toHaveCount(0);

  await Promise.all([xCtx.close(), oCtx.close()]);
});

test('keyboard: arrow keys move between playable cells and focus survives swaps', async ({ browser }) => {
  const xCtx = await browser.newContext();
  const oCtx = await browser.newContext();
  const x = await xCtx.newPage();
  const o = await oCtx.newPage();

  await x.goto('/');
  await x.locator('#new-game').click();
  await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
  await o.goto(x.url());
  await expect(x.locator('#opponent')).toHaveText('Opponent joined');

  await cell(x, 0).focus();
  await x.keyboard.press('ArrowRight');
  await expect(cell(x, 1)).toBeFocused();
  await x.keyboard.press('ArrowDown');
  await expect(cell(x, 4)).toBeFocused();
  await x.keyboard.press('Enter'); // places X in the middle
  await expect(cell(x, 4)).toHaveText('X');
  // The swap replaced the focused button; focus stays on the board.
  await expect(x.locator('#board').locator(':focus')).toHaveCount(1);

  // O moves; X's focus is untouched.
  await cell(o, 0).click();
  await expect(cell(x, 0)).toHaveText('O');
  await expect(x.locator('#board').locator(':focus')).toHaveCount(1);

  await Promise.all([xCtx.close(), oCtx.close()]);
});
