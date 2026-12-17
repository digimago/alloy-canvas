// Hover help in the code panel: a problem with its fix, and a function with
// its arguments and its section in the Alloy docs.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';

const FILE = join(import.meta.dirname, '.work', 'hints-code.alloy');
const disk = () => readFileSync(FILE, 'utf8');

test('hover help and fixes in the code panel', async ({ page }) => {
  await page.goto('/#open=hints-code.alloy');
  const original = disk();
  await page.getByRole('button', { name: /Code/ }).click();
  const editor = page.locator('.code-editor .cm-content');
  await expect(editor).toContainText('loki.source.kafka');
  const help = page.locator('.cm-tooltip-hover .cm-help');

  // The quoted call: what is wrong, and the fix.
  await page.locator('.code-editor .cm-problem-warning').first().hover();
  await expect(help.locator('.cm-help-problem')).toContainText('This is text in quotes, not a function call');
  await help.getByRole('button', { name: 'Make it a function call' }).click();
  await expect.poll(disk).toContain('brokers    = string.split(sys.env("BROKERS"))');
  await expect(editor).toContainText('brokers    = string.split(sys.env("BROKERS"))');

  // Now a call one argument short: the error, and what string.split takes.
  await page.mouse.move(0, 0);
  await page.locator('.code-editor .cm-problem-error').first().hover();
  await expect(help.locator('.cm-help-problem.error')).toContainText('string.split needs 2 arguments (text, separator), but has 1');
  await expect(help.locator('.cm-help-sig')).toHaveText('string.split(text, separator) → list');
  await expect(help.getByRole('link', { name: /string.split in the Alloy docs/ })).toHaveAttribute('href', /\/reference\/stdlib\/string\/#stringsplit$/);

  // The fix was one undo step.
  await editor.click();
  await page.keyboard.press('ControlOrMeta+z');
  await expect.poll(disk).toBe(original);
});
