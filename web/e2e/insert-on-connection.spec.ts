// Drop a component from the palette on a connection: it is put in between,
// in one undo step, but only on connections whose type it fits.
import { readFileSync } from 'node:fs';
import { join } from 'node:path';
import { expect, test, type Page } from '@playwright/test';

const FILE = join(import.meta.dirname, '.work', 'insert.alloy');
const disk = () => readFileSync(FILE, 'utf8');

/** Drags a palette component onto the middle of the connection the holder makes. */
async function dropOnEdge(page: Page, component: string, holder: string) {
  await page.getByPlaceholder('Search components…').fill(component);
  const item = page.locator('.pal-item', { hasText: new RegExp(`^${component.replaceAll('.', '\\.')}`) }).first();
  const path = page.locator(`.react-flow__edge[data-id*="${holder}"] path.react-flow__edge-path`);
  const midpoint = () =>
    path.evaluate((p: SVGPathElement) => {
      const pt = p.getPointAtLength(p.getTotalLength() / 2);
      const m = p.getScreenCTM()!;
      return `${pt.x * m.a + m.e},${pt.y * m.d + m.f}`;
    });
  // Wait until the canvas has settled: the edge is where it was a moment ago.
  let at = '';
  await expect.poll(async () => {
    const was = at;
    at = await midpoint();
    return at === was;
  }).toBe(true);
  const [x, y] = at.split(',').map(Number);
  const mid = { x, y };
  const pane = (await page.locator('.react-flow__pane').boundingBox())!;
  await item.dragTo(page.locator('.react-flow__pane'), { targetPosition: { x: mid.x - pane.x, y: mid.y - pane.y } });
}

test('drop a component on a connection to put it in between', async ({ page }) => {
  await page.goto('/#open=insert.alloy');
  await page.getByRole('button', { name: 'Components' }).click();
  const original = disk();

  // A metrics component does not fit a logs connection: nothing changes.
  await dropOnEdge(page, 'prometheus.relabel', 'loki.source.file.app');
  await page.waitForTimeout(500);
  expect(disk()).toBe(original);

  // loki.process fits: the source now sends to it, and it sends on to loki.write.
  await dropOnEdge(page, 'loki.process', 'loki.source.file.app');
  await expect.poll(disk).toContain('forward_to = [loki.process.default.receiver]');
  expect(disk()).toMatch(/loki\.process "default" \{\n\tforward_to = \[loki\.write\.out\.receiver\]\n\}/);
  await expect(page.locator('.react-flow__node[data-id$="/loki.process.default"]')).toBeVisible();
  await expect(page.locator('.react-flow__edge')).toHaveCount(3);

  // One undo step takes it all back.
  await page.locator('.react-flow__pane').click({ position: { x: 5, y: 5 } });
  await page.keyboard.press('ControlOrMeta+z');
  await expect.poll(disk).toBe(original);
  // And the canvas shows it again before the next drag.
  await expect(page.locator('.react-flow__node[data-id$="/loki.process.default"]')).toHaveCount(0);
  await expect(page.locator('.react-flow__edge')).toHaveCount(2);

  // And on a metrics connection a metrics component fits.
  await dropOnEdge(page, 'prometheus.relabel', 'prometheus.scrape.s');
  await expect.poll(disk).toContain('forward_to = [prometheus.relabel.default.receiver]');
  expect(disk()).toMatch(/prometheus\.relabel "default" \{\n\tforward_to = \[prometheus\.remote_write\.out\.receiver\]\n\}/);
});
