import { test, expect, type Page } from '@playwright/test';
import { viewports } from './helpers';

const cell = (page: Page, n: number) => page.locator(`#board [data-cell="${n}"]`);

async function boardBox(page: Page) {
  const box = await page.locator('#board .grid').boundingBox();
  expect(box).not.toBeNull();
  return box!;
}

for (const [name, size] of Object.entries(viewports)) {
  test.describe(`layout @ ${name}`, () => {
    test.use({ viewport: size });

    test('board does not move across live state changes', async ({ browser }) => {
      const xCtx = await browser.newContext({ viewport: size });
      const oCtx = await browser.newContext({ viewport: size });
      const x = await xCtx.newPage();
      const o = await oCtx.newPage();
      try {
        await x.goto('/');
        await x.locator('#new-game').click();
        await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
        await expect(x.locator('.share-panel')).toBeVisible();
        const ref = await boardBox(x);
        const same = async (label: string) => {
          const b = await boardBox(x);
          expect(b.y, `${label}: y`).toBeCloseTo(ref.y, 0);
          expect(b.x, `${label}: x`).toBeCloseTo(ref.x, 0);
          expect(b.width, `${label}: width`).toBeCloseTo(ref.width, 0);
        };

        // O joins: invite panel disappears.
        await o.goto(x.url());
        await expect(x.locator('#opponent')).toHaveText('Opponent joined');
        await expect(x.locator('.share-panel')).toHaveCount(0);
        await same('after O joined');

        // Moves.
        await cell(x, 4).click();
        await expect(cell(x, 4)).toHaveText('X');
        await expect(x.locator('#status')).toHaveText("Opponent's turn");
        await same('after X moved');
        await cell(o, 0).click();
        await expect(cell(x, 0)).toHaveText('O');
        await same('after O moved');

        // X wins with 4, 2, 6.
        await cell(x, 2).click();
        await expect(cell(x, 2)).toHaveText('X');
        await cell(o, 1).click();
        await expect(cell(x, 1)).toHaveText('O');
        await cell(x, 6).click();
        await expect(x.locator('#status')).toHaveText('You won!');
        await expect(x.locator('.result')).toBeVisible();
        await same('game over');

        // O offers a rematch: X sees the notice, board stays.
        await o.locator('#rematch').click();
        await expect(x.locator('#rematch-status')).toHaveText('Opponent wants a rematch');
        await same('rematch offered');
        // Fit rule: no page scroll.
        expect(await x.evaluate(() => document.documentElement.scrollHeight)).toBeLessThanOrEqual(size.height);

        // X accepts: fresh game (seats swapped), still the same spot.
        await x.locator('#rematch').click();
        await expect(cell(x, 4)).toBeEmpty();
        await expect(x.locator('.result')).toHaveCount(0);
        await same('after rematch');
      } finally {
        await Promise.all([xCtx.close(), oCtx.close()]);
      }
    });

    test('board does not move when the Reconnecting indicator shows', async ({ browser }) => {
      const xCtx = await browser.newContext({ viewport: size });
      const oCtx = await browser.newContext({ viewport: size });
      const x = await xCtx.newPage();
      const o = await oCtx.newPage();
      try {
        await x.goto('/');
        await x.locator('#new-game').click();
        await expect(x.locator('.share-panel')).toBeVisible();
        const ref = await boardBox(x);
        const same = async (label: string) => {
          const b = await boardBox(x);
          expect(Math.abs(b.x - ref.x), `${label}: x`).toBeLessThanOrEqual(0.5);
          expect(Math.abs(b.y - ref.y), `${label}: y`).toBeLessThanOrEqual(0.5);
        };
        // Same trigger the app reacts to when the socket drops.
        const drop = () => x.evaluate(() => document.body.dispatchEvent(new CustomEvent('htmx:wsClose')));
        const restore = () => x.evaluate(() => document.body.dispatchEvent(new CustomEvent('htmx:wsOpen')));

        await drop();
        await expect(x.locator('#connection')).toHaveText('Reconnecting…');
        await same('reconnecting (waiting)');
        await restore();
        await expect(x.locator('#connection')).toBeEmpty();
        await same('reconnected (waiting)');

        // Also with the opponent joined (no invite panel).
        await o.goto(x.url());
        await expect(x.locator('.share-panel')).toHaveCount(0);
        await same('after O joined');
        await drop();
        await expect(x.locator('#connection')).toHaveText('Reconnecting…');
        await same('reconnecting (in play)');
      } finally {
        await Promise.all([xCtx.close(), oCtx.close()]);
      }
    });

    test('footer is pinned to the viewport bottom on a short page', async ({ page }) => {
      await page.goto('/error/not-found');
      const main = await page.locator('main').boundingBox();
      const footer = await page.locator('.site-footer').boundingBox();
      expect(main).not.toBeNull();
      expect(footer).not.toBeNull();
      expect(footer!.y + footer!.height).toBeCloseTo(size.height, 0);
      expect(footer!.y).toBeGreaterThanOrEqual(main!.y + main!.height - 1);
      // No page scroll: the page is exactly one viewport tall.
      expect(await page.evaluate(() => document.documentElement.scrollHeight)).toBeLessThanOrEqual(size.height);
    });

    test('footer follows the content on a long page', async ({ page }) => {
      await page.goto('/error/not-found');
      await page.evaluate(() => {
        const m = document.querySelector('main')!;
        const pad = document.createElement('div');
        pad.style.height = '1500px';
        m.appendChild(pad);
      });
      const main = await page.locator('main').boundingBox();
      const footer = await page.locator('.site-footer').boundingBox();
      expect(footer!.y).toBeGreaterThanOrEqual(main!.y + main!.height - 1);
      expect(footer!.y).toBeLessThan(main!.y + main!.height + 100);
      expect(footer!.y).toBeGreaterThan(size.height);
    });
  });
}
