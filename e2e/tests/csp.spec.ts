import { test, expect } from '@playwright/test';

// The server sends a strict Content-Security-Policy; walk landing, game
// (htmx + websocket), and error pages and fail on any violation.
test('pages produce no CSP violations or console errors', async ({ browser }) => {
  const violations: string[] = [];
  const errors: string[] = [];
  const watch = async (ctx: Awaited<ReturnType<typeof browser.newContext>>) => {
    await ctx.exposeFunction('__cspViolation', (m: string) => violations.push(m));
    await ctx.addInitScript(() => {
      document.addEventListener('securitypolicyviolation', (e) =>
        (window as any).__cspViolation(`${e.violatedDirective} blocked ${e.blockedURI}`),
      );
    });
    ctx.on('console', (m) => m.type() === 'error' && errors.push(m.text()));
    ctx.on('weberror', (e) => errors.push(String(e.error())));
  };
  const xCtx = await browser.newContext();
  const oCtx = await browser.newContext();
  await watch(xCtx);
  await watch(oCtx);
  try {
    const x = await xCtx.newPage();
    const o = await oCtx.newPage();

    const landing = await x.goto('/');
    expect(landing?.headers()['content-security-policy']).toContain("frame-ancestors 'none'");
    await x.locator('#new-game').click();
    await expect(x.locator('#role')).toHaveText('You are X');

    await o.goto(x.url());
    await expect(x.locator('#opponent')).toHaveText('Opponent joined'); // websocket works under CSP
    await x.locator('#board [data-cell="4"]').click(); // htmx swap works under CSP
    await expect(o.locator('#board [data-cell="4"]')).toHaveText('X');
    await o.locator('#theme-toggle').click(); // app.js

    await xCtx.newPage().then((p) => p.goto('/error/not-found'));
    const third = await (await browser.newContext()).newPage();
    await watch(third.context());
    await third.goto(x.url());
    await expect(third).toHaveURL(/\/error\/full$/);
  } finally {
    await xCtx.close();
    await oCtx.close();
  }
  expect(violations).toEqual([]);
  expect(errors).toEqual([]);
});
