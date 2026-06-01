/**
 * CloakBrowser demo — opens bot-detection test pages and reports results.
 *
 * Run headless:  node browser_demo.js
 * Run visible:   node browser_demo.js --visible
 * With proxy:    node browser_demo.js --proxy http://user:pass@host:port
 * With humanize: node browser_demo.js --visible --humanize
 */

const { launch, launchContext, delay } = require('./browser');

function parseArgs() {
  const args = process.argv.slice(2);
  const opts = { headless: true, humanize: false, proxy: null };
  for (let i = 0; i < args.length; i++) {
    if (args[i] === '--visible') opts.headless = false;
    if (args[i] === '--humanize') opts.humanize = true;
    if (args[i] === '--proxy' && args[i + 1]) opts.proxy = args[++i];
  }
  return opts;
}

async function main() {
  const { headless, humanize, proxy } = parseArgs();

  console.log(`CloakBrowser demo`);
  console.log(`  headless : ${headless}`);
  console.log(`  humanize : ${humanize}`);
  console.log(`  proxy    : ${proxy ?? 'none'}`);
  console.log('');

  // ── Example 1: basic launch ──────────────────────────────────────────────
  const launchOpts = { headless, humanize };
  if (proxy) launchOpts.proxy = proxy;

  const browser = await launch(launchOpts);
  const context = await browser.newContext();
  const page = await context.newPage();

  // bot.sannysoft.com shows a table of detection results
  console.log('Opening bot.sannysoft.com ...');
  await page.goto('https://bot.sannysoft.com/', { waitUntil: 'networkidle' });
  await delay(1500, 2500);

  const rows = await page.$$eval('table tr', trs =>
    trs.map(tr => {
      const cells = [...tr.querySelectorAll('td')];
      return cells.map(c => c.innerText.trim()).join(' | ');
    }).filter(Boolean)
  ).catch(() => []);

  if (rows.length) {
    console.log('\n─── bot.sannysoft.com results ───');
    rows.forEach(r => console.log(r));
  } else {
    console.log('(Could not extract table — check screenshot if running --visible)');
  }

  // ── Example 2: launchContext shortcut ────────────────────────────────────
  console.log('\nOpening browserscan.net ...');
  const ctx2 = await launchContext({
    headless,
    humanize,
    locale: 'en-US',
    timezone: 'America/Chicago',
    viewport: { width: 1366, height: 768 },
    ...(proxy ? { proxy } : {}),
  });
  const page2 = await ctx2.newPage();
  await page2.goto('https://www.browserscan.net/bot-detection', { waitUntil: 'networkidle' });
  await delay(2000, 3000);

  const verdict = await page2.$eval('[class*="result"], [class*="score"], h2, h1', el =>
    el.innerText.trim()
  ).catch(() => '(could not read verdict)');
  console.log('BrowserScan verdict:', verdict);

  await browser.close();
  await ctx2.close();
  console.log('\nDone.');
}

main().catch(err => {
  console.error(err);
  process.exit(1);
});
