/**
 * MCP Browser Server — exposes CloakBrowser as tools your AI can call.
 * Runs as a stdio MCP server; add it to config/mcp.json to activate.
 *
 * The browser is a singleton: launch once, reuse across tool calls.
 * Call browser_close when done (or the process exits and it cleans up).
 */

const { Server } = require('@modelcontextprotocol/sdk/server/index.js');
const { StdioServerTransport } = require('@modelcontextprotocol/sdk/server/stdio.js');
const {
  CallToolRequestSchema,
  ListToolsRequestSchema,
} = require('@modelcontextprotocol/sdk/types.js');

const { launch, launchContext } = require('./browser');

// ── Singleton state ──────────────────────────────────────────────────────────
let _browser = null;
let _page = null;

async function getPage() {
  if (!_browser || !_page) throw new Error('Browser not launched. Call browser_launch first.');
  return _page;
}

// ── Tool definitions ─────────────────────────────────────────────────────────
const TOOLS = [
  {
    name: 'browser_launch',
    description: 'Launch a CloakBrowser instance (stealth Chromium). Must be called before other browser tools.',
    inputSchema: {
      type: 'object',
      properties: {
        headless: { type: 'boolean', description: 'false = visible window (default: true)' },
        proxy: { type: 'string', description: 'Proxy URL e.g. http://user:pass@host:port' },
        geoip: { type: 'boolean', description: 'Auto-match timezone/locale from proxy IP' },
        humanize: { type: 'boolean', description: 'Enable human-like mouse/keyboard timing' },
        locale: { type: 'string', description: 'Browser locale e.g. en-US' },
        timezone: { type: 'string', description: 'Browser timezone e.g. America/New_York' },
        fingerprint_seed: { type: 'string', description: 'Deterministic fingerprint seed (number as string)' },
      },
    },
  },
  {
    name: 'browser_close',
    description: 'Close the browser and release all resources.',
    inputSchema: { type: 'object', properties: {} },
  },
  {
    name: 'browser_navigate',
    description: 'Navigate to a URL and wait for the page to load.',
    inputSchema: {
      type: 'object',
      required: ['url'],
      properties: {
        url: { type: 'string', description: 'Full URL to navigate to' },
        wait_until: {
          type: 'string',
          enum: ['load', 'domcontentloaded', 'networkidle', 'commit'],
          description: 'When to consider navigation done (default: load)',
        },
        timeout: { type: 'number', description: 'Timeout ms (default: 30000)' },
      },
    },
  },
  {
    name: 'browser_screenshot',
    description: 'Take a screenshot of the current page. Returns base64-encoded PNG.',
    inputSchema: {
      type: 'object',
      properties: {
        full_page: { type: 'boolean', description: 'Capture full scrollable page (default: false)' },
        selector: { type: 'string', description: 'CSS selector to screenshot a specific element' },
      },
    },
  },
  {
    name: 'browser_get_text',
    description: 'Get the visible text content of the page or a specific element.',
    inputSchema: {
      type: 'object',
      properties: {
        selector: { type: 'string', description: 'CSS selector (omit to get full page text)' },
      },
    },
  },
  {
    name: 'browser_get_html',
    description: 'Get the outer HTML of the page or a specific element.',
    inputSchema: {
      type: 'object',
      properties: {
        selector: { type: 'string', description: 'CSS selector (omit to get full page HTML)' },
      },
    },
  },
  {
    name: 'browser_click',
    description: 'Click an element identified by CSS selector.',
    inputSchema: {
      type: 'object',
      required: ['selector'],
      properties: {
        selector: { type: 'string', description: 'CSS selector of element to click' },
        timeout: { type: 'number', description: 'Wait timeout ms (default: 10000)' },
      },
    },
  },
  {
    name: 'browser_type',
    description: 'Type text into an input/textarea element.',
    inputSchema: {
      type: 'object',
      required: ['selector', 'text'],
      properties: {
        selector: { type: 'string', description: 'CSS selector of the input' },
        text: { type: 'string', description: 'Text to type' },
        clear_first: { type: 'boolean', description: 'Clear existing value before typing (default: true)' },
        delay: { type: 'number', description: 'Delay ms between keystrokes for human-like typing' },
      },
    },
  },
  {
    name: 'browser_select_option',
    description: 'Select an option in a <select> dropdown.',
    inputSchema: {
      type: 'object',
      required: ['selector', 'value'],
      properties: {
        selector: { type: 'string', description: 'CSS selector of the <select>' },
        value: { type: 'string', description: 'Option value or label to select' },
      },
    },
  },
  {
    name: 'browser_wait_for_selector',
    description: 'Wait for an element matching a CSS selector to appear on the page.',
    inputSchema: {
      type: 'object',
      required: ['selector'],
      properties: {
        selector: { type: 'string', description: 'CSS selector to wait for' },
        timeout: { type: 'number', description: 'Max wait ms (default: 10000)' },
        state: {
          type: 'string',
          enum: ['attached', 'detached', 'visible', 'hidden'],
          description: 'Element state to wait for (default: visible)',
        },
      },
    },
  },
  {
    name: 'browser_evaluate',
    description: 'Run JavaScript in the page context and return the result.',
    inputSchema: {
      type: 'object',
      required: ['script'],
      properties: {
        script: { type: 'string', description: 'JS expression or function body to evaluate' },
      },
    },
  },
  {
    name: 'browser_get_url',
    description: 'Get the current page URL.',
    inputSchema: { type: 'object', properties: {} },
  },
  {
    name: 'browser_get_title',
    description: 'Get the current page title.',
    inputSchema: { type: 'object', properties: {} },
  },
  {
    name: 'browser_go_back',
    description: 'Navigate back in browser history.',
    inputSchema: { type: 'object', properties: {} },
  },
  {
    name: 'browser_go_forward',
    description: 'Navigate forward in browser history.',
    inputSchema: { type: 'object', properties: {} },
  },
  {
    name: 'browser_reload',
    description: 'Reload the current page.',
    inputSchema: { type: 'object', properties: {} },
  },
  {
    name: 'browser_scroll',
    description: 'Scroll the page to a position or element.',
    inputSchema: {
      type: 'object',
      properties: {
        selector: { type: 'string', description: 'CSS selector to scroll into view' },
        x: { type: 'number', description: 'Horizontal scroll position in px' },
        y: { type: 'number', description: 'Vertical scroll position in px' },
      },
    },
  },
  {
    name: 'browser_get_links',
    description: 'Get all hyperlinks on the page as [{text, href}] pairs.',
    inputSchema: {
      type: 'object',
      properties: {
        selector: { type: 'string', description: 'Scope to links inside this CSS selector' },
      },
    },
  },
];

// ── Tool handlers ────────────────────────────────────────────────────────────
async function handleTool(name, args) {
  switch (name) {
    case 'browser_launch': {
      if (_browser) {
        await _browser.close().catch(() => {});
        _browser = null;
        _page = null;
      }
      const opts = {
        headless: args.headless !== false,
        ...(args.proxy ? { proxy: args.proxy } : {}),
        ...(args.geoip ? { geoip: true } : {}),
        ...(args.humanize ? { humanize: true } : {}),
        ...(args.locale ? { locale: args.locale } : {}),
        ...(args.timezone ? { timezone: args.timezone } : {}),
        ...(args.fingerprint_seed ? { args: [`--fingerprint=${args.fingerprint_seed}`] } : {}),
      };
      _browser = await launch(opts);
      const ctx = await _browser.newContext();
      _page = await ctx.newPage();
      return `Browser launched (headless=${opts.headless}). Ready to use.`;
    }

    case 'browser_close': {
      if (_browser) {
        await _browser.close().catch(() => {});
        _browser = null;
        _page = null;
      }
      return 'Browser closed.';
    }

    case 'browser_navigate': {
      const page = await getPage();
      await page.goto(args.url, {
        waitUntil: args.wait_until || 'load',
        timeout: args.timeout || 30000,
      });
      return `Navigated to ${args.url} (title: ${await page.title()})`;
    }

    case 'browser_screenshot': {
      const page = await getPage();
      let buf;
      if (args.selector) {
        const el = await page.$(args.selector);
        if (!el) throw new Error(`Element not found: ${args.selector}`);
        buf = await el.screenshot();
      } else {
        buf = await page.screenshot({ fullPage: !!args.full_page });
      }
      return `data:image/png;base64,${buf.toString('base64')}`;
    }

    case 'browser_get_text': {
      const page = await getPage();
      if (args.selector) {
        return await page.$eval(args.selector, el => el.innerText).catch(() => '');
      }
      return await page.evaluate(() => document.body.innerText);
    }

    case 'browser_get_html': {
      const page = await getPage();
      if (args.selector) {
        return await page.$eval(args.selector, el => el.outerHTML).catch(() => '');
      }
      return await page.content();
    }

    case 'browser_click': {
      const page = await getPage();
      await page.click(args.selector, { timeout: args.timeout || 10000 });
      return `Clicked: ${args.selector}`;
    }

    case 'browser_type': {
      const page = await getPage();
      if (args.clear_first !== false) {
        await page.fill(args.selector, '');
      }
      await page.type(args.selector, args.text, { delay: args.delay || 0 });
      return `Typed into ${args.selector}`;
    }

    case 'browser_select_option': {
      const page = await getPage();
      await page.selectOption(args.selector, args.value);
      return `Selected "${args.value}" in ${args.selector}`;
    }

    case 'browser_wait_for_selector': {
      const page = await getPage();
      await page.waitForSelector(args.selector, {
        timeout: args.timeout || 10000,
        state: args.state || 'visible',
      });
      return `Element visible: ${args.selector}`;
    }

    case 'browser_evaluate': {
      const page = await getPage();
      const result = await page.evaluate(new Function(`return (${args.script})`));
      return JSON.stringify(result, null, 2);
    }

    case 'browser_get_url': {
      const page = await getPage();
      return page.url();
    }

    case 'browser_get_title': {
      const page = await getPage();
      return await page.title();
    }

    case 'browser_go_back': {
      const page = await getPage();
      await page.goBack();
      return `Went back to: ${page.url()}`;
    }

    case 'browser_go_forward': {
      const page = await getPage();
      await page.goForward();
      return `Went forward to: ${page.url()}`;
    }

    case 'browser_reload': {
      const page = await getPage();
      await page.reload();
      return `Reloaded: ${page.url()}`;
    }

    case 'browser_scroll': {
      const page = await getPage();
      if (args.selector) {
        await page.$eval(args.selector, el => el.scrollIntoView({ behavior: 'smooth' }));
        return `Scrolled ${args.selector} into view`;
      }
      await page.evaluate(({ x, y }) => window.scrollTo(x || 0, y || 0), args);
      return `Scrolled to (${args.x || 0}, ${args.y || 0})`;
    }

    case 'browser_get_links': {
      const page = await getPage();
      const scope = args.selector || 'body';
      const links = await page.$$eval(`${scope} a[href]`, anchors =>
        anchors.map(a => ({ text: a.innerText.trim(), href: a.href })).filter(l => l.href)
      );
      return JSON.stringify(links, null, 2);
    }

    default:
      throw new Error(`Unknown tool: ${name}`);
  }
}

// ── MCP Server setup ─────────────────────────────────────────────────────────
async function main() {
  const server = new Server(
    { name: 'browser', version: '1.0.0' },
    { capabilities: { tools: {} } }
  );

  server.setRequestHandler(ListToolsRequestSchema, async () => ({ tools: TOOLS }));

  server.setRequestHandler(CallToolRequestSchema, async (req) => {
    const { name, arguments: args } = req.params;
    try {
      const result = await handleTool(name, args || {});
      return {
        content: [{ type: 'text', text: String(result) }],
      };
    } catch (err) {
      return {
        content: [{ type: 'text', text: `Error: ${err.message}` }],
        isError: true,
      };
    }
  });

  // Clean up browser on exit
  process.on('exit', () => { if (_browser) _browser.close().catch(() => {}); });
  process.on('SIGINT', () => { if (_browser) _browser.close().catch(() => {}); process.exit(0); });

  const transport = new StdioServerTransport();
  await server.connect(transport);
}

main().catch(err => {
  process.stderr.write(`MCP browser server error: ${err.message}\n`);
  process.exit(1);
});
