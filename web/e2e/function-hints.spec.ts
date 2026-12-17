// A function call typed as text is spotted and turned into a call; a call
// with too few arguments is an error; typing a call into a row writes a call.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test } from '@playwright/test';

const FILE = join(import.meta.dirname, '.work', 'hints.alloy');
const disk = () => readFileSync(FILE, 'utf8');

test('quoted calls, argument counts and calls typed into rows', async ({ page }) => {
  await page.goto('/#open=hints.alloy');
  const original = disk();
  const node = page.locator('.react-flow__node[data-id$="/loki.source.kafka.k"]');
  // Only a warning on the node: an orange dot, not a red one.
  await expect(node.locator('.problem-dot.warn')).toBeVisible();

  await node.locator('.cnode').click();
  const brokers = page.locator('.inspector .attr', { has: page.locator('.attr-name', { hasText: /^brokers$/ }) });
  const hint = brokers.locator('.field-hint');
  await expect(hint).toContainText('This is text in quotes, not a function call');
  await expect(hint).toContainText('becomes the whole value, without [ ]');
  await hint.getByRole('button', { name: 'Make it a function call' }).click();
  await expect.poll(disk).toContain('brokers    = string.split(sys.env("BROKERS"))');

  // Now it is a call, and one argument short: an error, and the dot turns red.
  await expect(brokers.locator('.field-hint.error')).toContainText('string.split needs 2 arguments (text, separator), but has 1');
  await expect(node.locator('.problem-dot:not(.warn)')).toBeVisible();

  // One undo step back.
  await page.locator('.react-flow__pane').click({ position: { x: 5, y: 5 } });
  await page.keyboard.press('ControlOrMeta+z');
  await expect.poll(disk).toBe(original);

  // A call typed into a list row is written as a call, not as text.
  await node.locator('.cnode').click();
  const topics = page.locator('.inspector .attr', { has: page.locator('.attr-name', { hasText: /^topics$/ }) });
  await topics.getByRole('button', { name: '+ add item' }).click();
  await page.keyboard.type('sys.env("TOPIC")');
  await page.keyboard.press('Enter');
  await expect.poll(disk).toContain('topics     = ["t", sys.env("TOPIC")]');
});
