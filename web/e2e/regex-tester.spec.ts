// The regex tester: open it from a stage.regex field, try a sample, apply.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';

const FILE = join(import.meta.dirname, '.work', 'regex.alloy');

test('test a stage.regex expression on sample lines and apply it', async ({ page }) => {
  await page.goto('/#open=regex.alloy');
  await page.locator('.react-flow__node[data-id$="/loki.process.fw"] .cnode').click();
  await page.locator('.inspector .test-btn').click();
  await expect(page.locator('.code-tab-extra.active')).toHaveText(/Test/);

  await page.getByPlaceholder(/Paste log lines here/).fill('act=deny src=10.0.0.1 dst=10.0.0.2\nno address\nsrc=10.9.9.9');
  await expect(page.locator('.rx-summary')).toContainText('2 of 3');
  await expect(page.locator('.rx-results li').first().locator('.rx-chip')).toHaveText('src = "10.0.0.1"');

  // A broken expression shows Go's error and cannot be applied.
  const expr = page.locator('#rx-pattern');
  await expr.fill('src=(?P<src>\\S+');
  await expect(page.locator('.rx-error')).toContainText('missing closing )');
  await expect(page.getByRole('button', { name: 'Apply' })).toBeDisabled();

  await expr.fill('src=(?P<src>\\S+) dst=(?P<dst>\\S+)');
  await expect(page.locator('.rx-summary')).toContainText('1 of 3');
  await page.getByRole('button', { name: 'Apply' }).click();
  await expect(page.getByRole('button', { name: 'Apply' })).toBeDisabled();
  await expect.poll(() => readFileSync(FILE, 'utf8')).toContain('expression = `src=(?P<src>\\S+) dst=(?P<dst>\\S+)`');
});
