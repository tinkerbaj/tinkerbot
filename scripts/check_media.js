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
  
  // Check images on all pages
  const paths = ['/', '/membership', '/racquet-sports', '/swim', '/social', '/member-login', '/employment', '/membership/waitlist'];
  
  for (const p of paths) {
    const r = await get(base + p);
    const body = r.body;
    
    // Find all images
    const imgRegex = /<img[^>]*>/gi;
    let match;
    let hasAlt = 0, noAlt = 0;
    const alts = [];
    
    while ((match = imgRegex.exec(body)) !== null) {
      const tag = match[0];
      const altMatch = tag.match(/alt="([^"]*)"/i);
      const srcMatch = tag.match(/src="([^"]*)"/i);
      const src = srcMatch ? srcMatch[1] : 'unknown';
      
      if (altMatch) {
        hasAlt++;
        alts.push({ src: src.substring(0, 80), alt: altMatch[1] });
      } else {
        noAlt++;
        alts.push({ src: src.substring(0, 80), alt: '**NO ALT**' });
      }
    }
    
    console.log(`\n=== ${p} ===`);
    console.log(`Total images: ${hasAlt + noAlt}, With alt: ${hasAlt}, Without alt: ${noAlt}`);
    alts.forEach(a => console.log(`  [${a.alt === '**NO ALT**' ? 'MISSING' : 'OK'}] src=${a.src} alt="${a.alt}"`));
  }
  
  // Check for Open Graph / Twitter Card tags
  console.log('\n=== SOCIAL META TAGS ===');
  const home = await get(base + '/');
  const ogTags = home.body.match(/<meta[^>]*(?:og:|twitter:)[^>]*>/gi) || [];
  console.log(`Open Graph / Twitter Card tags found: ${ogTags.length}`);
  ogTags.forEach(t => console.log(' ', t));
  
  // Check for Facebook / Instagram links in HTML
  const fbLink = home.body.match(/facebook\.com/i) || home.body.match(/fb\.com/i);
  const instaLink = home.body.match(/instagram\.com/i);
  console.log('Facebook link in HTML:', fbLink ? 'YES' : 'NO');
  console.log('Instagram link in HTML:', instaLink ? 'YES' : 'NO');
  
  // Check favicon
  console.log('\n=== FAVICON ===');
  const hasFavicon = home.body.includes('favicon');
  console.log('Has favicon markup:', hasFavicon ? 'YES' : 'NO');
  
  // Check for viewport tag
  console.log('Has viewport meta tag:', home.body.includes('viewport') ? 'YES' : 'NO');
  
  // Check encoding
  console.log('Charset:', home.body.includes('iso-8859-1') ? 'iso-8859-1 (legacy!)' : 'other/not found');
  
  // Check for a skip-to-content link
  console.log('Has skip-to-main:', home.body.includes('skip-main') ? 'YES' : 'NO');
}

main().catch(console.error);
