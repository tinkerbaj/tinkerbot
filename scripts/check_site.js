const https = require('https');

function get(url) {
  return new Promise((resolve, reject) => {
    https.get(url, { headers: { 'User-Agent': 'Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36' } }, (res) => {
      let data = '';
      res.on('data', (chunk) => data += chunk);
      res.on('end', () => resolve({ status: res.statusCode, headers: res.headers, body: data }));
    }).on('error', reject);
  });
}

async function main() {
  const base = 'https://www.saltcreekclub.com';
  
  // Check homepage
  const home = await get(base);
  console.log('=== HOMEPAGE ===');
  console.log('Status:', home.status);
  
  const body = home.body;
  console.log('Size:', body.length, 'bytes');
  
  const title = body.match(/<title>([^<]*)<\/title>/);
  console.log('Title:', title ? title[1] : 'NOT FOUND');
  
  const desc = body.match(/<meta name="description" content="([^"]*)"/);
  console.log('Meta Desc:', desc ? desc[1] : 'NOT FOUND');
  
  const viewport = body.match(/<meta name="viewport" content="([^"]*)"/);
  console.log('Viewport:', viewport ? viewport[1] : 'NOT FOUND');
  
  const canonical = body.match(/<link rel="canonical" href="([^"]*)"/);
  console.log('Canonical:', canonical ? canonical[1] : 'NOT FOUND');
  
  const h1s = body.match(/<h1[^>]*>([^<]*)<\/h1>/g);
  console.log('H1 tags:', h1s ? h1s.length : 0);
  if (h1s) h1s.forEach(h => console.log('  -', h.replace(/<[^>]*>/g, '')));
  
  const h2s = body.match(/<h2[^>]*>([^<]*)<\/h2>/g);
  console.log('H2 tags:', h2s ? h2s.length : 0);
  if (h2s) h2s.forEach(h => console.log('  -', h.replace(/<[^>]*>/g, '')));
  
  const imgs = body.match(/<img[^>]*>/g);
  console.log('Images:', imgs ? imgs.length : 0);
  const imgsNoAlt = body.match(/<img(?![\s\S]*?alt=)[^>]*>/g);
  console.log('Images without alt:', imgsNoAlt ? imgsNoAlt.length : 0);
  
  console.log('Has JSON-LD:', body.includes('application/ld+json') ? 'YES' : 'NO');
  console.log('Has hreflang:', body.includes('hreflang') ? 'YES' : 'NO');
  console.log('Has Google Analytics:', body.includes('UA-215288114') ? 'YES (Universal Analytics)' : 'NO');
  console.log('Has GA4:', body.includes('G-') || body.includes('gtag') ? 'Check' : 'NO - UA only!');
  
  // Check subpages
  const pages = ['/membership', '/racquet-sports', '/swim', '/social', '/member-login', '/employment', '/membership/waitlist'];
  console.log('\n=== SUBPAGE CHECK ===');
  for (const p of pages) {
    const r = await get(base + p);
    const t = r.body.match(/<title>([^<]*)<\/title>/);
    const d = r.body.match(/<meta name="description" content="([^"]*)"/);
    console.log(`${r.status} ${p} | Title: "${t ? t[1] : 'N/A'}" | Desc: "${d ? d[1] : 'N/A'}"`);
  }
  
  // Check robots.txt
  const robots = await get(base + '/robots.txt');
  console.log('\n=== ROBOTS.TXT ===');
  console.log(robots.body.substring(0, 500));
  
  // Check sitemap
  const sitemap = await get(base + '/sitemap.xml');
  console.log('\n=== SITEMAP.XML ===');
  console.log('Status:', sitemap.status, '| Size:', sitemap.body.length);
  
  // Check for common broken links
  console.log('\n=== BROKEN LINK CHECK ===');
  const links = body.match(/href="([^"]+)"/g) || [];
  const internalLinks = links.filter(l => l.includes('saltcreekclub.com') || (l.startsWith('href="/') && !l.startsWith('href="//') && !l.startsWith('href="http')));
  console.log('Internal links on homepage:', internalLinks.length);
}

main().catch(console.error);
