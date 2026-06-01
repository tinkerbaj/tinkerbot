# SEO Report: citydeal.ba — 2025-07-07

## Executive Summary

- 🚨 **Sitemap includes a broken `localhost:4200` URL** that Googlebot wastes crawl budget on
- 🚨 **No canonical tags** anywhere — risk of duplicate content issues
- 🚨 **No structured data (schema.org)** — missing rich result opportunities (Product, Organization, BreadcrumbList, FAQPage)
- 🚨 **Google Analytics UA (Universal Analytics) still in use** — deprecated since July 2024, data collection may be broken
- ⚠️ **Sitemap is 3 years stale** (lastmod 2022-06-22), missing all actual offer/deal pages
- ⚠️ **H1 hidden on homepage via `display:none`** — Google may discount it
- ⚠️ **OG / Twitter meta tags are static** — same values on every page
- ⚠️ **Only 5 active offers total** across the site — very thin content inventory

---

## Priority Action Table

| Priority | Issue | Impact | Effort | Recommendation |
|----------|-------|--------|--------|----------------|
| P1 | `localhost:4200` in sitemap index | High | Low | Remove `http://localhost:4200/serversite.xml` from `/sitemap.xml` |
| P1 | No canonical tags on any page | High | Low | Add self-referencing `<link rel="canonical" href="https://citydeal.ba/...">` to every indexable page |
| P1 | No structured data | High | Medium | Add JSON-LD: Organization (home), WebSite (sitewide), Product (offers), BreadcrumbList (all pages) |
| P1 | UA-30087842-1 still in use | High | Medium | Migrate to GA4 measurement ID immediately |
| P2 | Sitemap missing all offer pages | High | High | Dynamically generate sitemap with all active offer URLs; include lastmod with actual dates |
| P2 | H1 hidden with `display:none` | Medium | Low | Remove the `display:none` wrapper so the H1 is visibly rendered |
| P2 | OG/twitter tags are static | Medium | Low | Generate per-page OG title, description, and image dynamically |
| P2 | Only 5 offers live | Medium | High | Prioritise adding new deals, especially in empty categories (Ljepota, Zdravlje, Avio putovanja) |
| P3 | Meta description on /hoteli is thin | Low | Low | Improve: "Rezervirajte najbolje hotele uz CityDeal popuste — pošaljite upit i dobijte ponudu" |
| P3 | Twitter card markup is broken | Low | Low | Fix `twitter:url` to page URL, fix `twitter:card` to "summary_large_image" |

---

## 1. Technical SEO

### Crawlability

**robots.txt**: ✅ Functional but minimal
- `User-agent: *` with `Disallow:` (empty) — allows everything
- No sitemap reference in robots.txt (should point to `Sitemap: https://citydeal.ba/sitemap.xml`)

**Sitemap** (`/sitemap.xml`): ❌ Multiple problems
1. **Contains a `localhost:4200` entry**: `<sitemap><loc>http://localhost:4200/serversite.xml</loc></sitemap>` — Googlebot will try to crawl this and fail. This is a development URL that leaked into production.
2. **Stale**: All entries have `lastmod: 2022-06-22T12:37:20.994Z` — over 3 years old.
3. **Missing offer pages**: Only 10 static page URLs. None of the individual deal pages (e.g. `/ponuda/hotel-han-4-otkrijte-caroliju-planine...`) appear in the sitemap.
4. **Includes non-indexable pages**: `/prijava` (login), `/registracija` (register), `/reset`, `/profil`, `/payment/success`, `/payment/failed` — these should not be in a sitemap.

**Internal linking**: ✅ Decent
- Navigation has clear links: Naslovnica, Hoteli, Avio karte, Kontakt
- Footer has good internal link structure with category pages
- Category pages linked from sidebar

**Crawl budget**: The `localhost:4200` entry wastes crawl budget. Fix immediately.

### Indexability

**Canonical tags**: ❌ **Missing completely** — no `<link rel="canonical">` on any page checked. This is a significant risk for duplicate content issues, especially if the site is accessible via both `www` and non-www, or via query parameters.

**noindex directives**: ✅ No accidental noindex found.

**HTTPS**: ✅ Site loads over HTTPS.

**URL structure**: ✅ Clean, descriptive, hyphen-separated URLs: `/ponude/0/sve-ponude`, `/hoteli`, `ponuda/hotel-han-4-...`

### Core Web Vitals

Not measured directly via PageSpeed Insights (no Google API key available), but observations:

**Potential issues**:
- Preconnect to fonts.googleapis.com ✅
- Multiple render-blocking resources: jQuery v2.0.3 (very old), Bootstrap, Font Awesome 4.7.0
- Montserrat font from Google Fonts (loaded via CSS)
- Many JS bundles loaded: webpack, framework, main, _app, page-specific chunks
- Google Analytics, OneSignal (push notifications), Google AdSense — three third-party scripts loaded early
- The loads a Google Tag Manager iframe (`ns.html`) — adds overhead

**Image optimization**: ❌ Many images use `data:image/gif;base64,...` as src with lazy loading and noscript alternatives. This is the Next.js Image component pattern but increases initial HTML size.

### Mobile Friendliness

- Viewport meta tag with `maximum-scale=1` — this prevents pinch-zoom, a bad practice for accessibility
- Responsive design via Bootstrap ✅
- Navbar collapses on mobile ✅
- Need to verify with Google's Mobile-Friendly Test

---

## 2. On-Page SEO

### Homepage (`/`)

| Element | Status | Content |
|---------|--------|---------|
| Title tag | ✅ OK | "Popusti, vaučeri, sniženja - CityDeal BiH" (47 chars) |
| Meta description | ✅ OK | "Svakog dana vam donosimo nove zanimljive ponude u Vašem gradu sa popustima od 50 % pa ak i do 90%! Kupovina u nekoliko lakih koraka." (158 chars) |
| H1 | ❌ HIDDEN | `<div style="display:none"><h1>Popusti, vaučeri, sniženja - CityDeal BiH</h1></div>` — H1 exists but is hidden |
| Meta keywords | ❌ Outdated | Still present (Google ignores since 2009) |
| OG tags | ⚠️ Static | Same og:title/description on every page |
| Canonical | ❌ Missing | |

### Hoteli (`/hoteli`)

| Element | Status | Content |
|---------|--------|---------|
| Title tag | ✅ OK | "Citydeal.ba - Hoteli" (short but descriptive) |
| Meta description | ❌ Thin | "Citydeal.ba upit za hotele" — only 26 chars, not compelling |
| H1 | ✅ Visible | "Hoteli" |
| Canonical | ❌ Missing | |

### Sve ponude (`/ponude/0/sve-ponude`)

| Element | Status | Content |
|---------|--------|---------|
| Title tag | ⚠️ OK | "Sve ponude - Popusti - CityDeal BiH" |
| Meta description | ⚠️ OK | "Budite dio grupne kupovine koja će nam omogućiti da svi dobijemo popuste za kupovinu u kategoriji Sve ponude" |
| H1 | ❌ HIDDEN | `<div style="display:none"><h1>Sve ponude</h1></div>` — same issue as homepage |

### Structured Data (Schema.org)

❌ **No structured data found on any page.** Critical missed opportunities:

- **Organization** markup on homepage (with logo, address, phone, social profiles)
- **WebSite** markup with search action (for the site search)
- **Product** markup on individual offer pages (with price, discount, availability)
- **BreadcrumbList** on every page
- **FAQPage** on `/static/faq` page

### Image SEO

- Logo has `alt="Citydeal.ba"` ✅
- Social icons use descriptive alt text (`facebook icon`, `twitter icon`, `instagram icon`) ✅
- Many images use Next.js `data:image/gif` lazy loading pattern — this works but increases HTML payload
- Logo loaded from `../../../assets/images/ct-logo.png` — mixed relative paths

---

## 3. Content Analysis

### Content Inventory
- **Total active offers: 5** (very low for a deals/coupon marketplace)
- **Categories with offers**: Putovanja (8 total across subcats), Wellness & Spa (2), Edukacija (1)
- **Categories with ZERO offers**: Ljepota (0), Zdravlje (0), Ostalo (0), Avio i bus putovanja (0), Crna Gora (0)
- Offers date back to 2021 — some are very old (e.g., NLP course from July 2021)

### Content Quality
- Individual offer pages have rich content: descriptions, terms, location, images ✅
- Static pages (O nama, Kako radi, FAQ, Uslovi) exist but are basic
- **No blog or informational content** — all pages are either static info pages or deal pages. No topical authority building.

### Keyword Gaps (estimated)
The site targets Bosnian/Hrvatski/Serbian market. Likely competing for:
- "popusti [grad]" (discounts in [city])
- "vaučeri" (vouchers)
- "putovanja sa popustom" (discounted travel)
- Without GSC access, exact keyword data is unavailable, but the thin content inventory limits ranking potential.

---

## 4. Off-Page SEO

### Analytics & Tracking

❌ **Google Analytics UA-30087842-1** — This is Universal Analytics, which stopped processing data as of July 1, 2024. The site needs to migrate to **GA4** immediately. If not already migrated, all analytics data since July 2024 has been lost.

Also includes: Google Tag Manager iframe snippet and Google AdSense.

### Social Media
- Facebook: CityDeal.ba ✅
- Twitter/X: citydealba ✅
- Instagram: citydeal.ba ✅
- Social icons in footer — but no `rel="me"` for verification

### Backlink Profile
- Not checked (requires external tools like Ahrefs or Semrush)

---

## 5. Recommendations — Ordered by Priority

### P1 — Fix Today

1. **Remove `localhost:4200` from sitemap.xml** — Edit the sitemap index XML and delete the `<sitemap><loc>http://localhost:4200/serversite.xml</loc></sitemap>` entry.

2. **Add canonical tags** — Add `<link rel="canonical" href="https://citydeal.ba/..." />` to every indexable page in the Next.js layout/head component.

3. **Add Organization + WebSite structured data** — Add JSON-LD in the `<head>` of the homepage:
```json
{
  "@context": "https://schema.org",
  "@type": "Organization",
  "name": "CityDeal BiH",
  "url": "https://citydeal.ba",
  "logo": "https://citydeal.ba/assets/images/ct-logo.png",
  "address": {
    "@type": "PostalAddress",
    "streetAddress": "Zelenih Beretki 14",
    "addressLocality": "Sarajevo",
    "addressCountry": "BA"
  },
  "contactPoint": {
    "@type": "ContactPoint",
    "telephone": "+387-33-943-150",
    "contactType": "customer service"
  },
  "sameAs": [
    "https://www.facebook.com/CityDeal.ba/",
    "https://twitter.com/citydealba",
    "https://www.instagram.com/citydeal.ba/"
  ]
}
```

4. **Migrate to GA4** — Replace UA-30087842-1 with a GA4 measurement ID (G-XXXXXXXX). This is urgent as UA stopped processing data.

### P2 — Plan This Sprint

5. **Fix H1 visibility** — Remove `style="display:none"` from the H1 wrapper on homepage and offer listing pages. Let the H1 render visibly.

6. **Generate dynamic sitemap** — Create a sitemap that includes all individual offer pages with correct `lastmod` dates. Exclude login/register/profile pages. Submit to Google Search Console.

7. **Add per-page OG/twitter meta tags** — Generate unique OG title, description, and image for each offer page rather than using the homepage defaults.

8. **Fix Twitter card markup** — Correct `twitter:url` to point to the page URL (not the image), fix `twitter:card` to `"summary_large_image"`.

9. **Fix H1 on offer listing pages** — Remove `display:none` wrapper.

### P3 — Schedule This Quarter

10. **Improve meta descriptions on subpages** — /hoteli, /aviokarte, and static pages need compelling, keyword-rich descriptions.

11. **Remove meta keywords tag** — It's unused by Google.

12. **Add Product structured data to offer pages** — Each individual deal should have Product schema with name, description, price, priceCurrency (BAM), availability, image, offers.

13. **Add BreadcrumbList structured data** — On every page for navigation context in SERPs.

14. **Fix `maximum-scale=1`** — Remove or change to `initial-scale=1` to allow pinch-zoom on mobile.

15. **Add Sitemap reference to robots.txt**: `Sitemap: https://citydeal.ba/sitemap.xml`

### P4 — Backlog

16. **Increase content inventory** — Add new deals, especially in empty categories. Aim for minimum 20-30 active offers.

17. **Blog/content marketing** — Add informational content about travel destinations, spa guides, etc. to build topical authority around the Bosnian market.

18. **Refresh old deals** — The NLP course (2021) has been up for 4+ years. Refresh or remove old content.

19. **Audit site speed** — Run PageSpeed Insights and fix render-blocking resources (jQuery 2.0 → modern, Bootstrap, Font Awesome 4 → icons sprite or SVG).

20. **Set up Google Search Console** — Monitor indexing status, crawl errors, and search queries.

---

## Key Observations

- **CMS/Platform**: Next.js (SSR with `getServerSideProps`) — good for SEO foundation
- **Site has been running since at least 2021** (copyright shows 2026, some offers from 2021)
- **The business model is a daily deals marketplace** (Groupon-style) — typically relies on fresh content
- **The thin offer inventory (5 deals) is the biggest business/SEO problem** — there's just not enough content to rank for meaningful keyword volume
- **The admin panel at `admin.citydeal.ba` is exposed** — internal API endpoints are visible in page source (e.g. `https://admin.citydeal.ba/api/offers`)

---

*Analysed: 2025-07-07 | Sources: robots.txt, sitemap.xml, homepage, /hoteli, /ponude/0/sve-ponude, /static/about_us | Note: Google Search Console access was not available, so GSC-specific checks (index coverage, query performance) were skipped.*
