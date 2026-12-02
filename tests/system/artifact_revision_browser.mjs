import assert from 'node:assert/strict';
import {mkdir, readFile, writeFile} from 'node:fs/promises';
import {chromium} from '../../guest-browser/node_modules/playwright-core/index.mjs';

const [base, evidence, mode] = process.argv.slice(2);
const original = '\n# Original 报告\r\n\r\n<script>literal text</script>\r\n';
const normalized = original.replaceAll('\r\n', '\n');
const resultPath = evidence + '/browser-revisions.json';
const actionPath = ref => '/artifact?ref=' + encodeURIComponent(ref);
const urlAt = path => new URL(path, base);
const pathOf = value => {
  const url = new URL(value);
  return url.pathname + url.search;
};
const browser = await chromium.launch({
  headless: true,
  ...(process.env.STEWARD_BROWSER_EXECUTABLE ? {executablePath: process.env.STEWARD_BROWSER_EXECUTABLE} : {}),
});

try {
  await mkdir(evidence, {recursive: true});
  if (mode) {
    const {views} = JSON.parse(await readFile(resultPath, 'utf8'));
    const context = await browser.newContext();
    const page = await context.newPage();
    const recorded = views[0];
    if (mode === 'revoked') {
      const reply = await context.request.post(urlAt(recorded.editAction).href, {form: recorded.retryForm});
      assert.equal(reply.status(), 403);
      assert.equal((await context.request.get(urlAt(actionPath(recorded.newRef)).href)).status(), 403);
    } else if (mode === 'cold') {
      await page.goto(urlAt(recorded.taskPath).href);
      await page.getByRole('link', {name: 'Preview report.md'}).click();
      await page.getByRole('link', {name: 'Latest revision'}).click();
      assert.equal(await page.locator('pre').textContent(), recorded.newText);
      const download = await context.request.get(urlAt(actionPath(recorded.newRef)).href);
      assert.equal(await download.text(), recorded.newText);
      const blocked = await context.request.post(urlAt(recorded.editAction).href, {form: recorded.retryForm});
      assert.equal(blocked.status(), 404);
      await writeFile(evidence + '/browser-recovery.json', JSON.stringify({revoked: true, cold: true, staleBinding: true}, null, 2));
    } else {
      throw Error('unknown test mode ' + mode);
    }
    await context.close();
  } else {
    const views = [];
    for (const [task, theme, width] of [
      ['markdown-light-desktop', 'light', 1250], ['markdown-dark-mobile', 'dark', 390],
      ['text-light-mobile', 'light', 390], ['text-dark-desktop', 'dark', 1250],
    ]) {
      const javaScriptEnabled = task !== 'text-light-mobile';
      const context = await browser.newContext({colorScheme: theme, viewport: {width, height: 900}, javaScriptEnabled});
      const page = await context.newPage();
      const errors = [];
      page.on('pageerror', error => errors.push(error.message));
      const taskPath = '/tasks/task:' + task;
      const fileName = task.startsWith('markdown') ? 'report.md' : 'report.txt';
      const taskPage = await page.goto(base + taskPath);
      assert.equal(taskPage.status(), 200);
      const link = page.getByRole('link', {name: 'Preview ' + fileName});
      const oldPath = await link.getAttribute('href');
      const oldRef = urlAt(oldPath).searchParams.get('ref');
      await link.click();
      assert.equal(await page.locator('main pre').textContent(), normalized);
      assert.equal(await page.locator('main pre script').count(), 0);
      await page.getByRole('link', {name: 'Edit', exact: true}).click();
      const editPath = pathOf(page.url());
      const editor = page.getByRole('textbox', {name: 'File contents'});
      assert.equal(await editor.inputValue(), normalized);
      await page.getByRole('button', {name: 'Save revision'}).click();
      assert.equal(await page.getByRole('status').textContent(), 'No changes to save.');
      assert.equal(urlAt(pathOf(page.url())).searchParams.get('ref'), oldRef);

      await page.goto(base + editPath);
      const second = await context.newPage();
      await second.goto(base + editPath);
      const form = await page.locator('main form').evaluate(node => ({
        action: node.getAttribute('action'), values: Object.fromEntries(new FormData(node)),
      }));
      const newText = '\n# Revised 报告\n\n<script>literal new text</script>\n';
      const staleDraft = 'An alternate draft that stays visible after a conflict.';
      await editor.fill(newText);
      await second.getByRole('textbox', {name: 'File contents'}).fill(staleDraft);
      const geometry = await editor.evaluate(node => {
        const css = getComputedStyle(node);
        const button = node.form.querySelector('button');
        return {input: node.value.length, fontSize: parseInt(css.fontSize), background: css.backgroundColor,
          theme: getComputedStyle(document.documentElement).colorScheme, saveHeight: button.getBoundingClientRect().height,
          viewport: innerWidth, documentWidth: document.documentElement.scrollWidth};
      });
      assert.ok(geometry.input > 10 && geometry.viewport === geometry.documentWidth);
      assert.equal(geometry.fontSize, width < 760 ? 16 : 14);
      assert.ok(geometry.saveHeight >= (width < 760 ? 44 : 36));
      assert.equal(geometry.theme, theme);
      await page.screenshot({path: evidence + '/edit-' + task + '.png'});

      // Competing submissions from simultaneously opened native forms. Let
      // the named winner receive its commit before observing the stale form.
      await page.getByRole('button', {name: 'Save revision'}).click();
      assert.equal(await page.getByRole('status').textContent(), 'Revision saved.');
      const newRef = urlAt(pathOf(page.url())).searchParams.get('ref');
      assert.notEqual(newRef, oldRef);
      assert.equal(await page.locator('pre').textContent(), newText);
      await page.screenshot({path: evidence + '/saved-' + task + '.png'});
      const conflict = second.waitForResponse(response => response.request().method() === 'POST');
      await second.getByRole('button', {name: 'Save revision'}).click();
      assert.equal((await conflict).status(), 409);
      assert.match(await second.getByRole('alert').textContent(), /A newer revision was saved/);
      assert.equal(await second.getByRole('textbox', {name: 'Your draft'}).inputValue(), staleDraft);
      assert.equal(await second.getByRole('button', {name: 'Save revision'}).count(), 0);
      await second.getByRole('link', {name: 'Latest revision'}).click();
      assert.equal(await second.locator('pre').textContent(), newText);

      const retryForm = {...form.values, text: newText};
      const repeat = await context.request.post(urlAt(form.action).href, {form: retryForm, maxRedirects: 0});
      assert.equal(repeat.status(), 303);
      assert.equal(urlAt(repeat.headers().location).searchParams.get('ref'), newRef);
      await second.goto(urlAt(repeat.headers().location).href);
      assert.equal(await second.getByRole('status').textContent(), 'This revision was already saved.');

      const downloaded = await context.request.get(urlAt(actionPath(newRef)).href);
      assert.equal(await downloaded.text(), newText);
      assert.match(downloaded.headers()['content-disposition'], /attachment/);
      const oldDownload = await context.request.get(urlAt(actionPath(oldRef)).href);
      assert.equal(await oldDownload.text(), original);
      const another = urlAt(oldPath);
      another.searchParams.set('task', 'task:missing');
      assert.equal((await context.request.get(another.href)).status(), 404);
      another.searchParams.set('task', 'task:' + (task === 'markdown-light-desktop' ? 'markdown-dark-mobile' : 'markdown-light-desktop'));
      assert.equal((await context.request.get(another.href)).status(), 404);
      assert.equal((await context.request.post(another.href, {form: retryForm})).status(), 404);

      await page.getByRole('link', {name: 'Open original'}).click();
      assert.equal(await page.locator('pre').textContent(), normalized);
      assert.notEqual(await page.getByRole('link', {name: 'Latest revision'}).count(), 0);
      assert.equal(await page.getByRole('link', {name: 'Edit', exact: true}).count(), 0);
      await page.getByRole('link', {name: 'Back to task'}).click();
      await page.getByRole('link', {name: 'Preview ' + fileName}).click();
      await page.getByRole('link', {name: 'Latest revision'}).click();
      assert.equal(await page.locator('pre').textContent(), newText);

      if (views.length === 0) {
        const directExecution = await page.goto(base + '/tasks/executions/' + task + '-root');
        assert.equal(directExecution.status(), 200);
        const file = page.locator('details[data-execution-file-preview]');
        await file.locator('summary').click();
        assert.equal(await file.locator('pre').textContent(), original);
        await file.getByRole('link', {name: 'Open preview'}).click();
        await page.getByRole('link', {name: 'Latest revision'}).click();
        assert.equal(await page.locator('pre').textContent(), newText);
      }
      assert.deepEqual(errors, []);
      views.push({taskPath, editAction: form.action, retryForm, oldRef, newRef, newText, geometry, javaScriptEnabled});
      await context.close();
    }
    await writeFile(resultPath, JSON.stringify({views}, null, 2));
    console.log('4 Task delivery browser journeys passed, including new and old bytes, conflicts and duplicate saves');
  }
} finally {
  await browser.close();
}
