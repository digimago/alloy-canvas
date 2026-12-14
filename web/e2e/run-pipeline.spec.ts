// Run a sample through a loki.process block with the real alloy binary.
import { execFileSync } from 'node:child_process';
import { expect, test } from '@playwright/test';

const hasAlloy = (() => {
  try {
    execFileSync('alloy', ['--version'], { stdio: 'ignore' });
    return true;
  } catch {
    return false;
  }
})();

test('run sample lines through every stage, following forward_to into the next loki.process', async ({ page }) => {
  test.skip(!hasAlloy, 'alloy is not on PATH');
  await page.goto('/#open=run.alloy');
  await page.locator('.react-flow__node[data-id$="/loki.process.fw"] .cnode').click();
  await page.getByRole('button', { name: /Run sample/ }).click();
  await expect(page.locator('#run-labels')).toHaveValue('job="sample"');

  await page.getByPlaceholder(/Paste log lines here/).fill('src=10.0.0.1 act=deny\nsrc=10.0.0.2 act=allow\nno fields');
  await page.getByRole('button', { name: 'Run', exact: true }).click();

  // The run follows forward_to into loki.process "tag"; the last block is shown first.
  const blocks = page.locator('.run-block');
  await expect(blocks).toHaveText([/loki\.process "fw"/, /loki\.process "tag"/], { timeout: 20_000 });
  await expect(page.locator('.run-stage')).toHaveText([/static_labels\s*2/]);
  await expect(page.locator('.run-results li').first().locator('.run-labels .run-chip.run-new')).toHaveText('checked="yes"');
  await expect(page.locator('.run-next')).toContainText('does not send its entries anywhere');

  await blocks.first().click();
  const stages = page.locator('.run-stage');
  await expect(stages).toHaveText([/regex\s*3/, /labels\s*3/, /drop\s*2/]);
  await expect(page.locator('.run-dropped')).toContainText('src=10.0.0.2 act=allow');
  await expect(page.locator('.run-next')).toContainText('loki.process "tag"');

  await stages.nth(1).click();
  const first = page.locator('.run-results li').first();
  await expect(first.locator('.run-labels .run-chip.run-new')).toHaveText('act="deny"');
  await expect(first.locator('.run-extracted')).toContainText('src="10.0.0.1"');
});
