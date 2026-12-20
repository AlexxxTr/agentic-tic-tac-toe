import { test, expect, type Page } from '@playwright/test';

const cell = (page: Page, n: number) => page.locator(`#board [data-cell="${n}"]`);
const status = (page: Page) => page.locator('#status');

test('full game with live updates, then a third visitor is rejected', async ({ browser }) => {
  const xCtx = await browser.newContext();
  const oCtx = await browser.newContext();
  const thirdCtx = await browser.newContext();
  const x = await xCtx.newPage();
  const o = await oCtx.newPage();

  // X opens / and starts a fresh game from the landing page.
  await x.goto('/');
  await x.locator('#new-game').click();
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

test('rematch swaps roles live, without reloading', async ({ browser }) => {
  const xCtx = await browser.newContext();
  const oCtx = await browser.newContext();
  const x = await xCtx.newPage();
  const o = await oCtx.newPage();

  await x.goto('/');
  await x.locator('#new-game').click();
  await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
  const gameURL = x.url();
  await o.goto(gameURL);
  await expect(x.locator('#opponent')).toHaveText('Opponent joined');

  // No rematch while the game is running.
  await expect(x.locator('#rematch')).toHaveCount(0);

  for (const [p, n] of [[x, 0], [o, 3], [x, 1], [o, 4], [x, 2]] as [Page, number][]) {
    await cell(p, n).click();
  }
  await expect(status(x)).toHaveText('You won!');
  await expect(status(o)).toHaveText('You lost');

  let reloads = 0;
  for (const p of [x, o]) p.on('framenavigated', () => reloads++);

  // X asks; O is told live and sees the offer.
  await x.locator('#rematch').click();
  await expect(x.locator('#rematch-status')).toHaveText('Waiting for opponent to accept rematch');
  await expect(o.locator('#rematch-status')).toHaveText('Opponent wants a rematch');
  await expect(o.locator('#rematch')).toHaveText('Accept rematch');

  // O accepts: roles swap, board resets, previous O now moves first as X.
  await o.locator('#rematch').click();
  await expect(o.locator('#role')).toHaveText('You are X');
  await expect(x.locator('#role')).toHaveText('You are O');
  await expect(status(o)).toHaveText('Your turn');
  await expect(status(x)).toHaveText("Opponent's turn");
  await expect(x.locator('#board .cell:not(:empty)')).toHaveCount(0);
  await expect(x.locator('#rematch')).toHaveCount(0);

  await cell(o, 4).click();
  await expect(cell(o, 4)).toHaveText('X');
  await expect(cell(x, 4)).toHaveText('X'); // pushed to the new O
  await expect(status(x)).toHaveText('Your turn');
  expect(reloads).toBe(0);
  expect(x.url()).toBe(gameURL);

  await Promise.all([xCtx.close(), oCtx.close()]);
});

test('X cannot move until O has joined', async ({ browser }) => {
  const xCtx = await browser.newContext();
  const oCtx = await browser.newContext();
  const x = await xCtx.newPage();
  const o = await oCtx.newPage();

  await x.goto('/');
  await x.locator('#new-game').click();
  await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
  const gameURL = x.url();

  // Waiting: status says so and no cell is playable.
  await expect(status(x)).toHaveText('Waiting for opponent to join');
  await expect(x.locator('#board .cell')).toHaveCount(9);
  await expect(x.locator('#board .cell:not([disabled])')).toHaveCount(0);
  await expect(x.locator('#board .player-you .player-sub')).not.toHaveText('Playing X');

  // A forced POST is rejected server-side and nothing is placed.
  const res = await x.request.post(`${gameURL}/move`, {
    form: { cell: '4' },
    headers: { 'HX-Request': 'true' },
  });
  expect(res.status()).toBe(200);
  expect(await res.text()).toContain('Wait for your opponent to join');
  await expect(x.locator('#board .cell:not(:empty)')).toHaveCount(0);

  // O joins: X's cells unlock live, without reloading.
  let reloads = 0;
  x.on('framenavigated', () => reloads++);
  await o.goto(gameURL);
  await expect(status(x)).toHaveText('Your turn');
  await expect(x.locator('#board .cell:not([disabled])')).toHaveCount(9);
  await expect(status(o)).toHaveText("Opponent's turn");
  await expect(x.locator('#board .cell:not(:empty)')).toHaveCount(0);

  await cell(x, 4).click();
  await expect(cell(o, 4)).toHaveText('X');
  expect(reloads).toBe(0);

  await Promise.all([xCtx.close(), oCtx.close()]);
});
