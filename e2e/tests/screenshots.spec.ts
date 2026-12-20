import { test } from '@playwright/test';
import { mkdirSync } from 'node:fs';
import { forEachState, setTheme, settle, themes, viewports, type Viewport } from './helpers';

// Screenshots are CI artifacts for human review (no pixel-diff gating).
const outDir = 'screenshots';

test('screenshots: every state x theme x viewport', async ({ browser }) => {
  test.setTimeout(300_000);
  mkdirSync(outDir, { recursive: true });

  await forEachState(browser, async (state, page) => {
    for (const vp of Object.keys(viewports) as Viewport[]) {
      await page.setViewportSize(viewports[vp]);
      for (const theme of themes) {
        await setTheme(page, theme);
        await settle(page);
        await page.screenshot({ path: `${outDir}/${state}-${theme}-${vp}.png`, fullPage: true, animations: 'disabled' });
      }
    }
    await page.setViewportSize(viewports.desktop);
  });
});
