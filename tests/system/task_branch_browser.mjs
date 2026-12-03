import {mkdir, writeFile} from 'node:fs/promises';
import {chromium} from '../../guest-browser/node_modules/playwright-core/index.mjs';

const [url, evidence, original, sequence, instruction, originalRoot] = process.argv.slice(2);
await mkdir(evidence, {recursive: true});
const options = {headless: true};
if (process.env.STEWARD_BROWSER_EXECUTABLE) options.executablePath = process.env.STEWARD_BROWSER_EXECUTABLE;
const browser = await chromium.launch(options);
let page;
try {
  const context = await browser.newContext({viewport: {width: 1400, height: 920}});
  page = await context.newPage();
  page.setDefaultTimeout(8000);
  const originalPath = '/tasks/' + original;
  await page.goto(url + originalPath);
  await page.getByLabel('Workspace access token', {exact: true}).fill(process.env.STEWARD_WEB_TEST_TOKEN);
  await page.getByRole('button', {name: 'Open workspace'}).click();
  await page.waitForURL(url + originalPath);
  const delivery = page.locator('#task-delivery-' + sequence);
  const branchButton = delivery.getByRole('button', {name: 'Branch from reply', exact: true});
  await branchButton.waitFor();
  if (!(await delivery.innerText()).includes('F078_SECOND')) throw Error('Selected delivery does not contain the second result');
  const sourceKey = delivery.locator('form[action="/task/branch"] input[name="source_id"]');
  const sourceField = await sourceKey.elementHandle();
  const initialKey = await sourceKey.inputValue();
  const poll = await page.waitForResponse(response => {
    const address = new URL(response.url());
    return address.pathname === '/api/updates' && address.searchParams.get('view') === originalPath;
  });
  if (poll.status() !== 304 && poll.status() !== 200) throw Error('Original Task could not refresh');
  await poll.finished();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  if (!initialKey || !await sourceField.evaluate(field => field.isConnected) || await sourceKey.inputValue() !== initialKey) {
    throw Error('Refreshing the same delivery replaced the pending branch request');
  }
  await page.screenshot({path: evidence + '/source-desktop.png'});
  const creation = page.waitForResponse(response => new URL(response.url()).pathname === '/task/branch' && response.request().method() === 'POST');
  await branchButton.click();
  const response = await creation;
  if (response.status() !== 303) throw Error('Create branch did not redirect: ' + await response.text());
  const form = Object.fromEntries(new URLSearchParams(response.request().postData()));
  if (form.source_id !== initialKey) throw Error('The branch submit lost its original request key');
  const location = response.headers().location;
  await page.waitForURL(url + location);
  const sourceLink = page.getByRole('link', {name: 'View source reply', exact: true});
  await sourceLink.waitFor();
  await sourceLink.click();
  await page.waitForURL(target => target.hash === '#task-delivery-' + sequence);
  if (!(await delivery.innerText()).includes('F078_SECOND')) throw Error('Source link did not open the exact delivery');
  await page.goto(url + location);
  const field = page.getByLabel('New instruction', {exact: true});
  const send = page.getByRole('button', {name: 'Send instruction', exact: true});
  await field.waitFor();
  for (const colorScheme of ['light', 'dark']) {
    await page.emulateMedia({colorScheme});
    for (const width of [1400, 390]) {
      await page.setViewportSize({width, height: 920});
      await page.reload();
      await page.waitForFunction(theme => getComputedStyle(document.documentElement).colorScheme === theme, colorScheme);
      await field.fill(instruction);
      const metrics = await send.evaluate(button => {
        const bounds = button.getBoundingClientRect();
        const style = getComputedStyle(button);
        return {height: bounds.height, withinViewport: bounds.right <= innerWidth,
          overflow: document.documentElement.scrollWidth > innerWidth,
          font: style.fontFamily, background: style.backgroundColor};
      });
      if (metrics.overflow || !metrics.withinViewport || metrics.height < (width === 390 ? 44 : 32)) {
        throw Error('Branch control is clipped or undersized: ' + JSON.stringify(metrics));
      }
      await page.screenshot({path: evidence + '/branch-' + width + '-' + colorScheme + '.png'});
    }
  }
  const result = page.waitForResponse(value => new URL(value.url()).pathname === '/task/branch/continue' && value.request().method() === 'POST');
  await send.click();
  const continuation = await result;
  if (continuation.status() !== 303) throw Error('Sending branch instruction failed: ' + await continuation.text());
  await page.getByText(instruction, {exact: true}).first().waitFor();
  await page.goto(url + '/tasks/executions/' + originalRoot);
  await delivery.getByRole('button', {name: 'Branch from reply', exact: true}).waitFor();
  await writeFile(evidence + '/browser.json', JSON.stringify({location, form,
    continuation: Object.fromEntries(new URLSearchParams(continuation.request().postData())),
    source: originalPath, sequence: Number(sequence), checked: ['exact source link', 'request key retained through live refresh', 'native POSTs', 'desktop/mobile light/dark']}, null, 2) + '\n');
} catch (error) {
  if (page) {
    await page.screenshot({path: evidence + '/failure.png'});
    await writeFile(evidence + '/failure.txt', await page.locator('body').innerText());
  }
  throw error;
} finally {
  await browser.close();
}
