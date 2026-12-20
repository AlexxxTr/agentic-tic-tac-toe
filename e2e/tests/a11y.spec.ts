import AxeBuilder from '@axe-core/playwright';
import { test, expect } from '@playwright/test';
import { forEachState, setTheme, settle, themes } from './helpers';

test('axe: no serious/critical/moderate violations in any state, light and dark', async ({ browser }) => {
  test.setTimeout(120_000);
  const failures: string[] = [];

  await forEachState(browser, async (state, page) => {
    for (const theme of themes) {
      await setTheme(page, theme);
      await settle(page);
      const { violations } = await new AxeBuilder({ page }).analyze();
      for (const v of violations) {
        if (v.impact !== 'serious' && v.impact !== 'critical' && v.impact !== 'moderate') continue;
        const targets = v.nodes.map((n) => n.target.join(' ')).join('; ');
        failures.push(`[${state}/${theme}] ${v.id} (${v.impact}): ${v.help} -> ${targets}`);
      }
    }
  });

  expect(failures, `axe violations:\n${failures.join('\n')}`).toEqual([]);
});
