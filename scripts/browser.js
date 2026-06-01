/**
 * Stealth browser utility using CloakBrowser (https://github.com/CloakHQ/CloakBrowser)
 * Patches Chromium at the C++ level — passes reCAPTCHA v3, Cloudflare Turnstile,
 * FingerprintJS, and BrowserScan out of the box.
 *
 * Usage (CommonJS):
 *   const { launch, launchContext, launchPersistentContext } = require('./browser');
 *
 *   // Headless (default)
 *   const browser = await launch();
 *   const page = await browser.newPage();
 *   await page.goto('https://example.com');
 *   await browser.close();
 *
 *   // Visible window
 *   const browser = await launch({ headless: false });
 *
 *   // With proxy + auto GeoIP matching
 *   const browser = await launch({
 *     proxy: 'http://user:pass@host:port',
 *     geoip: true,
 *   });
 *
 *   // One-call context (page-ready immediately)
 *   const context = await launchContext({ locale: 'en-US', timezone: 'America/New_York' });
 *   const page = await context.newPage();
 *
 *   // Persistent profile (saves cookies / localStorage between runs)
 *   const context = await launchPersistentContext('./my-profile', { headless: false });
 */

// CloakBrowser ships as ESM; use dynamic import so this file stays CommonJS
// and existing scripts (check_site.js, etc.) are unaffected.
async function _cloak() {
  return import('cloakbrowser');
}

/**
 * Launch a CloakBrowser instance.
 *
 * @param {object} [opts]
 * @param {boolean} [opts.headless=true]         false = visible window
 * @param {string}  [opts.proxy]                 'http://user:pass@host:port' or 'socks5://...'
 * @param {boolean} [opts.geoip=false]           auto-detect timezone/locale from proxy IP
 * @param {string}  [opts.timezone]              e.g. 'America/New_York'
 * @param {string}  [opts.locale]                e.g. 'en-US'
 * @param {boolean} [opts.humanize=false]        human-like mouse/keyboard timing
 * @param {string}  [opts.humanPreset]           'careful' for slower deliberate actions
 * @param {object}  [opts.humanConfig]           fine-grained humanize settings
 * @param {string[]}[opts.args]                  extra Chrome/fingerprint flags
 * @param {boolean} [opts.stealth_args=true]     use CloakBrowser stealth defaults
 * @returns {Promise<import('playwright-core').Browser>}
 */
async function launch(opts = {}) {
  const { launch: _launch } = await _cloak();
  return _launch(opts);
}

/**
 * Launch + create a browser context in one call.
 * Useful when you want page-level settings (UA, viewport, locale) set upfront.
 *
 * @param {object} [opts]
 * @param {boolean} [opts.headless=true]
 * @param {string}  [opts.proxy]
 * @param {boolean} [opts.geoip=false]
 * @param {string}  [opts.timezone]
 * @param {string}  [opts.locale]
 * @param {boolean} [opts.humanize=false]
 * @param {string}  [opts.userAgent]
 * @param {{width:number,height:number}} [opts.viewport]
 * @param {string[]}[opts.args]
 * @returns {Promise<import('playwright-core').BrowserContext>}
 */
async function launchContext(opts = {}) {
  const { launchContext: _launchContext } = await _cloak();
  return _launchContext(opts);
}

/**
 * Launch with a persistent profile directory.
 * Cookies, localStorage, and session data survive between runs.
 *
 * @param {string} profileDir   path to profile directory (created if absent)
 * @param {object} [opts]       same options as launch()
 * @returns {Promise<import('playwright-core').BrowserContext>}
 */
async function launchPersistentContext(profileDir, opts = {}) {
  const { launchPersistentContext: _lpc } = await _cloak();
  return _lpc(profileDir, opts);
}

/**
 * Pre-download the CloakBrowser binary without opening a browser.
 * Call once during setup / CI before tests run.
 */
async function ensureBinary() {
  const { ensureBinary: _ensure } = await _cloak();
  return _ensure();
}

/**
 * Print CloakBrowser binary version and cache location.
 */
async function binaryInfo() {
  const { binaryInfo: _info } = await _cloak();
  return _info();
}

/**
 * Human-like delay: random ms between min and max.
 * Use when humanize=false but you still want some pacing.
 */
function delay(min = 500, max = 1500) {
  const ms = Math.floor(Math.random() * (max - min + 1)) + min;
  return new Promise(r => setTimeout(r, ms));
}

module.exports = { launch, launchContext, launchPersistentContext, ensureBinary, binaryInfo, delay };
