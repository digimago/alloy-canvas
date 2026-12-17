// Deprecated function names (split, env, …) are explained where they are used
// and updated to their new names in one click, one undo step.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';

const FILE = join(import.meta.dirname, '.work', 'deprecated.alloy');
const disk = () => readFileSync(FILE, 'utf8');

test('explain and update deprecated function names', async ({ page }) => {
  await page.goto('/#open=deprecated.alloy');
  const original = disk();
  await expect(page.getByRole('button', { name: '0 errors · 5 warnings' })).toBeVisible();

  // Under the field: what each old name is called now, and one button for all three.
  await page.locator('.react-flow__node[data-id$="/local.file_match.logs"] .cnode').click();
  const note = page.locator('.inspector .attr', { has: page.locator('.attr-name', { hasText: /^path_targets$/ }) }).locator('.deprecation');
  await expect(note).toContainText('split → string.split');
  await expect(note).toContainText('to_lower → string.to_lower');
  await expect(note).toContainText('env → sys.env');
  await expect(note.getByRole('link', { name: 'string.split in the Alloy docs' })).toHaveAttribute('href', /\/docs\/alloy\/v\d+\.\d+\/reference\/stdlib\/string\/#stringsplit$/);
  await note.getByRole('button', { name: 'Update 3 old names' }).click();
  await expect.poll(disk).toContain('"__path__" = string.split(sys.env("LOG_DIRS"), ",")[0]');
  expect(disk()).toContain('"job" = string.to_lower(sys.env("JOB"))');
  expect(disk()).toContain('values = {env = trim_space(env("ENV"))}'); // another block: untouched
  await expect(note).toHaveCount(0);

  // One undo step takes it back.
  await page.locator('.react-flow__pane').click({ position: { x: 5, y: 5 } });
  await page.keyboard.press('ControlOrMeta+z');
  await expect.poll(disk).toBe(original);

  // The problem list updates all of them in the open files at once.
  await page.getByRole('button', { name: '0 errors · 5 warnings' }).click();
  const summary = page.locator('.problems-pop .deprecation-summary');
  await expect(summary).toContainText('5 deprecated function names in the open files');
  await summary.getByRole('button', { name: 'Update all' }).click();
  await expect.poll(disk).toContain('values = {env = string.trim_space(sys.env("ENV"))}');
  expect(disk()).not.toMatch(/[^.](split|to_lower|trim_space|env)\(/);
  await expect(page.getByRole('button', { name: 'No problems' })).toBeVisible();
});
