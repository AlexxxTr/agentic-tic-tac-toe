import { expect, test, type Browser, type BrowserContext, type Page } from '@playwright/test';
import { settle } from './helpers';

// Regression: forced dark (data-theme="dark") must match the OS-driven dark
// palette, and forced light must match light, whatever the OS scheme is.

type Scheme = 'light' | 'dark';
type Mode = 'system' | 'light' | 'dark';

const cycle: Mode[] = ['light', 'dark', 'system']; // after System, the toggle order

type Paint = { bg: string; color: string; border: string };
type Snapshot = Record<string, Paint>;

const selectors: Record<string, string> = {
  body: 'body',
  card: '.card',
  status: '#status',
  cell0: '#board [data-cell="0"]',
  cell1: '#board [data-cell="1"]',
  mini0: '.mini-board > span:not(.win)',
  miniWin: '.mini-board > span.win',
};

async function snapshot(page: Page): Promise<Snapshot> {
  return page.evaluate((sels) => {
    const out: Record<string, { bg: string; color: string; border: string }> = {};
    for (const [key, sel] of Object.entries(sels)) {
      const el = document.querySelector(sel);
      if (!el) continue;
      const cs = getComputedStyle(el);
      out[key] = {
        bg: cs.backgroundColor,
        color: cs.color,
        border: cs.borderTopColor,
      };
    }
    return out;
  }, selectors);
}

/**
 * Reference palette: a fresh context whose OS scheme is `scheme` and whose
 * stored preference is "system", i.e. the media-query path only.
 */
async function referenceFor(browser: Browser, cookiesFrom: BrowserContext, url: string, scheme: Scheme) {
  const ctx = await browser.newContext({ colorScheme: scheme });
  try {
    await ctx.addCookies(await cookiesFrom.cookies());
    await ctx.addInitScript(() => {
      localStorage.setItem('ttt-theme', 'system');
    });
    const page = await ctx.newPage();
    await page.goto(url);
    await settle(page);
    return snapshot(page);
  } finally {
    await ctx.close();
  }
}

/** Click the toggle until data-theme equals `want`, then wait for a settled paint. */
async function clickUntil(page: Page, want: Mode) {
  for (let i = 0; i < 3; i++) {
    const cur = await page.evaluate(() => document.documentElement.dataset.theme ?? 'system');
    if (cur === want) break;
    await page.locator('#theme-toggle').click();
  }
  await expect(page.locator('html')).toHaveAttribute('data-theme', want);
}

function expectedScheme(mode: Mode, os: Scheme): Scheme {
  return mode === 'system' ? os : mode;
}

async function checkCycle(
  browser: Browser,
  page: Page,
  url: string,
  os: Scheme,
  keys: string[],
) {
  const cookies = page.context();
  const refs: Record<Scheme, Snapshot> = {
    light: await referenceFor(browser, cookies, url, 'light'),
    dark: await referenceFor(browser, cookies, url, 'dark'),
  };
  // The two reference palettes must actually differ, or the check is vacuous.
  expect(refs.light.card.bg).not.toBe(refs.dark.card.bg);

  await page.emulateMedia({ colorScheme: os });
  await page.reload();
  await settle(page);
  // Toggle starts at System (no stored preference).
  const steps: Mode[] = ['system', ...cycle];
  for (const mode of steps) {
    await clickUntil(page, mode);
    await settle(page);
    const got = await snapshot(page);
    const want = refs[expectedScheme(mode, os)];
    for (const key of keys) {
      expect(got[key], `${url} os=${os} mode=${mode} ${key}`).toEqual(want[key]);
    }
  }
}

test('theme: landing matches the expected palette in every mode, OS light and dark', async ({ browser }) => {
  test.setTimeout(120_000);
  for (const os of ['light', 'dark'] as Scheme[]) {
    const ctx = await browser.newContext({ colorScheme: os });
    try {
      const page = await ctx.newPage();
      await page.goto('/');
      await expect(page.locator('#new-game')).toBeVisible();
      await page.evaluate(() => localStorage.removeItem('ttt-theme'));
      await checkCycle(browser, page, '/', os, ['body', 'card', 'mini0', 'miniWin']);
    } finally {
      await ctx.close();
    }
  }
});

test('theme: game board (marked, disabled, playable cells) matches the expected palette in every mode', async ({ browser }) => {
  test.setTimeout(180_000);
  for (const os of ['light', 'dark'] as Scheme[]) {
    const xCtx = await browser.newContext({ colorScheme: os });
    const oCtx = await browser.newContext({ colorScheme: os });
    try {
      const x = await xCtx.newPage();
      const o = await oCtx.newPage();
      await x.goto('/');
      await x.locator('#new-game').click();
      await expect(x).toHaveURL(/\/g\/[a-z0-9]{6}$/);
      const gameURL = x.url();
      await o.goto(gameURL);
      await expect(x.locator('#opponent')).toHaveText('Opponent joined');
      await x.locator('#board [data-cell="0"]').click();
      await expect(x.locator('#board [data-cell="0"]')).not.toBeEmpty();
      await expect(o.locator('#status')).toHaveText('Your turn');

      // X: cell 0 marked, cell 1 disabled-empty. O: cell 0 marked, cell 1 playable.
      await checkCycle(browser, x, gameURL, os, ['body', 'card', 'status', 'cell0', 'cell1']);
      await checkCycle(browser, o, gameURL, os, ['body', 'card', 'status', 'cell0', 'cell1']);
    } finally {
      await xCtx.close();
      await oCtx.close();
    }
  }
});
