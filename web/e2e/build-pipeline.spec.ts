// Acceptance test: build file_match → source.file → process → write
// on an empty canvas, only with the mouse and the inspector, and get valid Alloy.
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test, type Page } from '@playwright/test';

const FILE = join(import.meta.dirname, '.work', 'pipeline.alloy');
const disk = () => readFileSync(FILE, 'utf8');

async function drop(page: Page, component: string, x: number, y: number) {
  await page.getByPlaceholder('Search components…').fill(component);
  const item = page.locator('.pal-item', { hasText: new RegExp(`^${component.replaceAll('.', '\\.')}`) }).first();
  await item.dragTo(page.locator('.react-flow__pane'), { targetPosition: { x, y } });
  await expect(page.locator(`.react-flow__node[data-id$="/${component}.default"]`)).toBeVisible();
  await page.keyboard.press('Escape'); // close the inspector so the canvas keeps its size
}

async function connect(page: Page, from: [string, string], to: [string, string]) {
  const edges = await page.locator('.react-flow__edge').count();
  const handle = ([node, id]: [string, string]) => page.locator(`.react-flow__node[data-id$="/${node}"] [data-handleid="${id}"]`);
  const a = (await handle(from).boundingBox())!;
  const b = (await handle(to).boundingBox())!;
  await page.mouse.move(a.x + a.width / 2, a.y + a.height / 2);
  await page.mouse.down();
  await page.mouse.move(b.x + b.width / 2, b.y + b.height / 2, { steps: 8 });
  await page.mouse.up();
  await expect(page.locator('.react-flow__edge')).toHaveCount(edges + 1);
}

async function setValue(page: Page, node: string, attr: string, value: string, path?: string) {
  await page.locator(`.react-flow__node[data-id$="/${node}"] .cnode`).click();
  const scope = path ? page.locator('.inspector .block', { has: page.locator('.block-toggle', { hasText: path }) }) : page.locator('.inspector');
  await scope.locator('.attr', { has: page.locator('.attr-name', { hasText: new RegExp(`^${attr}$`) }) }).first().locator('button.as-text').click();
  await page.keyboard.type(value);
  await page.keyboard.press('Enter');
}

test('build a logs pipeline from an empty canvas', async ({ page }) => {
  await page.goto('/#open=pipeline.alloy');
  await page.getByRole('button', { name: 'Components' }).click();

  await drop(page, 'local.file_match', 60, 80);
  await drop(page, 'loki.source.file', 60, 320);
  await drop(page, 'loki.process', 420, 320);
  await drop(page, 'loki.write', 780, 320);

  await connect(page, ['local.file_match.default', 'export:targets@R'], ['loki.source.file.default', 'attr:targets@L']);
  await connect(page, ['loki.source.file.default', 'attr:forward_to@R'], ['loki.process.default', 'export:receiver@L']);
  await connect(page, ['loki.process.default', 'attr:forward_to@R'], ['loki.write.default', 'export:receiver@L']);
  await expect(page.locator('.react-flow__edge')).toHaveCount(3);

  // Required values, through the inspector: a raw expression and a string.
  await setValue(page, 'local.file_match.default', 'path_targets', '[{"__path__" = "/var/log/*.log"}]');
  await page.locator('.react-flow__node[data-id$="/loki.write.default"] .cnode').click();
  await page.locator('.inspector > .add-block').selectOption('endpoint');
  await expect(page.locator('.inspector .block-toggle', { hasText: 'endpoint' })).toBeVisible();
  await setValue(page, 'loki.write.default', 'url', 'http://loki:3100/loki/api/v1/push', 'endpoint');

  // The last edit is written by the server: wait for it, then check the whole file.
  await expect.poll(disk).toContain('url = "http://loki:3100/loki/api/v1/push"');
  await expect(page.getByText('No problems')).toBeVisible();
  const text = disk();
  expect(text).toContain('path_targets = [{"__path__" = "/var/log/*.log"}]');
  expect(text).toMatch(/targets\s+= local\.file_match\.default\.targets/);
  expect(text).toMatch(/forward_to = \[loki\.process\.default\.receiver\]/);
  expect(text).toMatch(/forward_to = \[loki\.write\.default\.receiver\]/);
  expect(text).toContain('url = "http://loki:3100/loki/api/v1/push"');

  // Undo goes back one step at a time, through the server.
  await page.locator('.react-flow__pane').click({ position: { x: 5, y: 5 } });
  await page.keyboard.press('ControlOrMeta+z');
  await expect.poll(disk).not.toContain('url =');
  await page.keyboard.press('ControlOrMeta+Shift+z');
  await expect.poll(disk).toContain('url = "http://loki:3100/loki/api/v1/push"');

  // Alloy itself accepts the result (syntax and alloy validate; no git here, so no Deploy).
  await page.getByRole('button', { name: 'Check', exact: true }).click();
  await expect(page.getByRole('button', { name: '✓ Checked' })).toBeVisible({ timeout: 20_000 });
  await expect(page.getByRole('button', { name: /^Deploy/ })).toHaveCount(0);

  // Positions are kept outside the project, so they never reach a commit.
  expect(existsSync(FILE + '.canvas.json')).toBe(false);
  const layout = JSON.parse(readFileSync(join(import.meta.dirname, '.layouts', '.work', 'pipeline.alloy.canvas.json'), 'utf8'));
  expect(Object.keys(layout.nodes)).toHaveLength(4);
});
