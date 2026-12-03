import assert from 'node:assert/strict';
import {mkdir} from 'node:fs/promises';
import {chromium} from 'playwright-core';
import {selectValue} from '../tests/system/channels_controls.mjs';

const [base, evidence] = process.argv.slice(2);
const date = '2026-11-01';
await mkdir(evidence, {recursive: true});
const options = {headless: true};
if (process.env.STEWARD_BROWSER_EXECUTABLE) options.executablePath = process.env.STEWARD_BROWSER_EXECUTABLE;
const browser = await chromium.launch(options);
try {
  const page = await browser.newPage({reducedMotion: 'reduce'});
  const configs = await page.goto(base + '/tasks/configurations');
  assert.equal(configs.status(), 200, await page.locator('body').innerText());
  assert.ok(await configs.headerValue('x-steward-workbench-reader'));
  await page.getByRole('link', {name: 'Daily brief', exact: true}).click();
  await selectValue(page, page.locator('#brief-calendar'), 'brief-cal');
  await selectValue(page, page.locator('#brief-mail'), 'brief-mail');
  await page.getByLabel('Brief time zone').fill('America/New_York');
  await page.getByRole('button', {name: 'Allow read-only brief'}).press('Enter');
  await page.locator('#brief-date').fill(date);
  await page.getByRole('button', {name: 'Generate brief'}).press('Enter');
  assert.equal(new URL(page.url()).searchParams.get('date'), date);

  const meetings = page.getByRole('region', {name: 'Calendar meetings'});
  const decisions = page.getByRole('region', {name: 'Possible decisions from incoming mail'});
  assert.deepEqual(await meetings.locator('a > span:first-child').allTextContents(), ['Standup', 'Release review']);
  assert.equal(await meetings.getByRole('link', {name: 'Standup'}).getAttribute('href'), 'https://calendar.google.com/calendar/event?eid=standup');
  assert.equal(await meetings.locator('time').first().getAttribute('datetime'), '2026-11-01T09:00:00-05:00');
  const release = decisions.getByRole('link', {name: 'Decision needed: Release review'});
  assert.equal(await release.getAttribute('href'), 'https://mail.google.com/mail/u/brief-owner@example.test/#all/aa1');
  assert.equal(await decisions.getByRole('link', {name: 'Who can attend?'}).getAttribute('href'), 'https://mail.google.com/mail/u/brief-owner@example.test/#all/aa3');
  assert.equal(await decisions.getByRole('link', {name: 'Release review', exact: true}).getAttribute('href'), 'https://calendar.google.com/calendar/event?eid=release');
  assert.equal(await decisions.getByRole('listitem').count(), 2);
  const generated = await page.getByText('Generated', {exact: false}).last().textContent();
  await page.getByRole('button', {name: 'Generate brief'}).click();
  assert.equal(await page.getByText('Generated', {exact: false}).last().textContent(), generated);

  for (const width of [1400, 390]) {
    for (const theme of ['light', 'dark']) {
      await page.setViewportSize({width, height: 900});
      await page.evaluate(dark => document.documentElement.classList.toggle('dark', dark), theme === 'dark');
      await page.evaluate(() => document.fonts.ready);
      for (const control of [page.locator('#brief-date'), release]) {
        const box = await control.boundingBox();
        assert.ok(box && box.width > 0 && box.x >= 0 && box.x + box.width <= width);
      }
      assert.ok(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1));
      const colors = await release.evaluate(el => [getComputedStyle(el).color, getComputedStyle(document.body).backgroundColor]);
      assert.notEqual(colors[0], colors[1]);
      await page.screenshot({path: `${evidence}/daily-brief-${width}-${theme}.png`, fullPage: true});
    }
  }
} finally {
  await browser.close();
}
