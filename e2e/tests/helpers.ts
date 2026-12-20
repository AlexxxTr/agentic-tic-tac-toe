import { expect, type Browser, type Page } from '@playwright/test';

export type Theme = 'light' | 'dark';

export const themes: Theme[] = ['light', 'dark'];

export const viewports = {
  desktop: { width: 1100, height: 900 },
  mobile: { width: 375, height: 812 },
} as const;

export type Viewport = keyof typeof viewports;

const cell = (page: Page, n: number) => page.locator(`#board [data-cell="${n}"]`);
const status = (page: Page) => page.locator('#status');

/**
 * Make both theme mechanisms agree: the prefers-color-scheme media query
 * (system mode) and the explicit data-theme attribute set by the toggle.
 */
export async function setTheme(page: Page, theme: Theme) {
  await page.emulateMedia({ colorScheme: theme });
  await page.evaluate((t) => {
    document.documentElement.dataset.theme = t;
  }, theme);
}

/** Wait until every finite animation/transition on the page has finished. */
export async function settle(page: Page) {
  await page.evaluate(async () => {
    const finite = () =>
      document.getAnimations().filter((a) => {
        const end = a.effect?.getComputedTiming().endTime;
        return typeof end === 'number' && Number.isFinite(end);
      });
    // Pop-ins take ~2.5s; cap the wait so a stuck animation cannot hang a test.
    const cap = new Promise((r) => setTimeout(r, 5000));
    await Promise.race([Promise.allSettled(finite().map((a) => a.finished)), cap]);
    await new Promise((r) => requestAnimationFrame(() => r(null)));
  });
}

export type StateName =
  | 'landing'
  | 'waiting'
  | 'your-turn'
  | 'their-turn'
  | 'won'
  | 'lost'
  | 'draw'
  | 'rematch-offered'
  | 'error';

export const stateNames: StateName[] = [
  'landing', 'waiting', 'your-turn', 'their-turn', 'won', 'lost', 'draw', 'rematch-offered', 'error',
];

async function play(moves: [Page, number][]) {
  for (const [p, n] of moves) {
    await cell(p, n).click();
    await expect(cell(p, n)).not.toBeEmpty();
  }
}

/**
 * Drives real games with two browser contexts (X and O) and calls `visit` once
 * per page state while that page is live. `visit` may change theme/viewport.
 */
export async function forEachState(
  browser: Browser,
  visit: (state: StateName, page: Page) => Promise<void>,
) {
  const ctxs = [await browser.newContext(), await browser.newContext(), await browser.newContext()];
  try {
    const [x, o, third] = await Promise.all(ctxs.map((c) => c.newPage()));

    // Landing (fresh session, no game).
    await x.goto('/');
    await expect(x.locator('#new-game')).toBeVisible();
    await visit('landing', x);

    // Game 1: waiting -> your/their turn -> X wins -> rematch offered.
    await x.locator('#new-game').click();
    await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
    await expect(status(x)).toHaveText('Waiting for opponent to join'); // X cannot move before O joins
    await expect(x.locator('.share-panel')).toBeVisible();
    await visit('waiting', x);

    const gameURL = x.url();
    await o.goto(gameURL);
    await expect(x.locator('#opponent')).toHaveText('Opponent joined');
    await expect(x.locator('.share-panel')).toHaveCount(0);
    await expect(status(o)).toHaveText("Opponent's turn");
    await expect(status(x)).toHaveText('Your turn');
    await visit('your-turn', x);
    await visit('their-turn', o);

    await play([[x, 0], [o, 3], [x, 1], [o, 4], [x, 2]]);
    await expect(status(x)).toHaveText('You won!');
    await expect(status(o)).toHaveText('You lost');
    await visit('won', x);
    await visit('lost', o);

    await x.locator('#rematch').click();
    await expect(o.locator('#rematch-status')).toHaveText('Opponent wants a rematch');
    await visit('rematch-offered', o);

    // Error page: a third browser cannot join a full game.
    const err = await third.goto(gameURL);
    expect(err?.url()).toMatch(/\/error\/full$/);
    await visit('error', third);

    // Game 2 (new game from the finished one): draw.
    await o.locator('#rematch').click(); // accept: seats swap, board resets
    await expect(o.locator('#role')).toHaveText('You are X');
    // o is now X, x is now O.
    await play([[o, 0], [x, 1], [o, 2], [x, 4], [o, 3], [x, 5], [o, 7], [x, 6], [o, 8]]);
    await expect(status(o)).toHaveText('Draw');
    await visit('draw', o);
  } finally {
    await Promise.all(ctxs.map((c) => c.close()));
  }
}
