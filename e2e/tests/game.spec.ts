import { test, expect, type Page } from '@playwright/test';

const cell = (page: Page, n: number) => page.locator(`#board [data-cell="${n}"]`);
const status = (page: Page) => page.locator('#status');

test('full game with live updates, then a third visitor is rejected', async ({ browser }) => {
  const xCtx = await browser.newContext();
  const oCtx = await browser.newContext();
  const thirdCtx = await browser.newContext();
  const x = await xCtx.newPage();
  const o = await oCtx.newPage();

  // X opens / and lands on a fresh game.
  await x.goto('/');
  await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
  await expect(x.locator('#role')).toHaveText('You are X');
  await expect(x.locator('#opponent')).toHaveText('Waiting for opponent…');
  const gameURL = x.url();

  // O joins; X is told live, without reloading.
  await o.goto(gameURL);
  await expect(o.locator('#role')).toHaveText('You are O');
  await expect(x.locator('#opponent')).toHaveText('Opponent joined');
  await expect(status(x)).toHaveText('Your turn');
  await expect(status(o)).toHaveText("Opponent's turn");

  // X wins the top row: X 0, O 3, X 1, O 4, X 2. Each move must show up on the
  // other side live; navigation is counted to prove nobody reloads.
  let reloads = 0;
  for (const p of [x, o]) p.on('framenavigated', () => reloads++);

  const moves: [Page, Page, number, string][] = [
    [x, o, 0, 'X'],
    [o, x, 3, 'O'],
    [x, o, 1, 'X'],
    [o, x, 4, 'O'],
    [x, o, 2, 'X'],
  ];
  for (const [mover, watcher, n, mark] of moves) {
    await cell(mover, n).click();
    await expect(cell(mover, n)).toHaveText(mark);
    await expect(cell(watcher, n)).toHaveText(mark); // pushed, no reload
  }

  await expect(status(x)).toHaveText('You won!');
  await expect(status(o)).toHaveText('You lost');
  await expect(x.locator('#board .cell.win')).toHaveCount(3);
  expect(reloads).toBe(0);

  // A third browser cannot join.
  const third = await thirdCtx.newPage();
  await third.goto(gameURL);
  await expect(third).toHaveURL(/\/error\/full$/);

  await Promise.all([xCtx.close(), oCtx.close(), thirdCtx.close()]);
});
