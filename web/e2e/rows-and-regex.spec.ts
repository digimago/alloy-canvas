// Maps and lists are edited as rows (the app writes braces, commas and
// quotes); regex fields are edited without quotes and explain what is wrong.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test, type Page } from '@playwright/test';

const FILE = join(import.meta.dirname, '.work', 'rows.alloy');
const disk = () => readFileSync(FILE, 'utf8');
const attr = (page: Page, name: string) => page.locator('.inspector .attr', { has: page.locator('.attr-name', { hasText: new RegExp(`^${name}$`) }) }).first();

test('edit maps and lists as rows, and regex fields without quotes', async ({ page }) => {
  await page.goto('/#open=rows.alloy');
  await page.locator('.react-flow__node[data-id$="/loki.process.p"] .cnode').click();

  // A map: add a key that needs quotes, give it a value, remove the old key.
  const expressions = attr(page, 'expressions');
  await expect(expressions.locator('.entry-key')).toHaveValue('trace_id');
  await expressions.getByRole('button', { name: '+ add key' }).click();
  await page.keyboard.type('app.name');
  await page.keyboard.press('Enter');
  await expect.poll(disk).toMatch(/"app\.name" = ""/);
  await expressions.locator('.entry').nth(1).locator('.val-input:not(.entry-key)').fill('kubernetes.app');
  await page.keyboard.press('Enter');
  await expect.poll(disk).toMatch(/"app\.name" = "kubernetes\.app",/);
  await expressions.locator('.entry').first().getByRole('button', { name: 'Remove row' }).click();
  await expect.poll(disk).not.toContain('trace_id');

  // A required list that is not set yet (in a new block) starts with an empty row.
  await page.locator('.inspector select.add-block').last().selectOption('stage.label_drop');
  const values = attr(page, 'values');
  await values.locator('button.as-text').click();
  await page.keyboard.type('filename');
  await page.keyboard.press('Enter');
  await expect.poll(disk).toContain('values = ["filename"]');

  // A regex field shows no backticks; the file keeps them.
  const expression = attr(page, 'expression').locator('input.val-input');
  await expect(expression).toHaveValue('^(?P<ip>\\S+)');
  await expression.fill('^(?P<ip>\\S+ (x');
  await page.keyboard.press('Enter');
  await expect.poll(disk).toContain('expression = `^(?P<ip>\\S+ (x`');
  const check = attr(page, 'expression').locator('.field-check');
  await expect(check).toContainText('2 ( groups are never closed');
  await expect(check.locator('mark')).toHaveText('(');
});
