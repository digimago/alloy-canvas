// The relabel rule editor: what is wrong with a rule, the action as a choice,
// the fields that action uses as rows to fill in, and a summary in the title.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';

const FILE = join(import.meta.dirname, '.work', 'rules.alloy');
const disk = () => readFileSync(FILE, 'utf8');

test('edit a relabel rule', async ({ page }) => {
  await page.goto('/#open=rules.alloy');
  const original = disk();
  await page.locator('.react-flow__node[data-id$="/loki.relabel.r"] .cnode').click();
  // forward_to = [] is valid, but with nothing using it, the component has no outputs.
  const forwardTo = page.locator('.inspector .attr', { has: page.locator('.attr-name', { hasText: /^forward_to$/ }) });
  await expect(forwardTo.locator('.field-hint.warning')).toContainText('forward_to is empty and nothing uses loki.relabel.r, so it has no outputs');
  const rule = page.locator('.inspector .block.rule');
  await expect(rule.locator('.rule-summary')).toHaveText('empty');
  // Alloy's check, in plain words, before Alloy would refuse to start it.
  await expect(rule.locator('.field-hint.error')).toContainText('An empty rule does a replace, which needs target_label');
  // The fields replace uses, without "Show defaults".
  await expect(rule.locator('.attr-name')).toHaveText(['action', 'source_labels', 'separator', 'regex', 'target_label', 'replacement']);

  // Choose drop: only the fields drop uses, and nothing wrong any more.
  await rule.getByLabel('Action').selectOption('drop');
  await expect.poll(disk).toContain('action = "drop"');
  await expect(rule.locator('.rule-doc')).toHaveText('Drops it when regex matches the joined source_labels.');
  await expect(rule.locator('.attr-name')).toHaveText(['action', 'source_labels', 'separator', 'regex']);
  await expect(rule.locator('.field-hint.error')).toHaveCount(0);

  // Fill in source_labels from its offered row.
  await rule.locator('.attr', { has: page.locator('.attr-name', { hasText: /^source_labels$/ }) }).getByRole('button', { name: 'not set' }).click();
  await page.keyboard.type('job');
  await page.keyboard.press('Enter');
  await expect.poll(disk).toContain('source_labels = ["job"]');
  await expect(rule.locator('.rule-summary')).toHaveText('drop if ["job"] =~ "(.*)"');

  // Each change was one undo step.
  await page.locator('.react-flow__pane').click({ position: { x: 5, y: 5 } });
  await page.keyboard.press('ControlOrMeta+z');
  await page.keyboard.press('ControlOrMeta+z');
  await expect.poll(disk).toBe(original);
});
