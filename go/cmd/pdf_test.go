package main

import (
	"fmt"
	"os"
	"testing"
)

func TestGeneratePDFs(t *testing.T) {
	tests := []struct {
		name    string
		title   string
		content string
	}{
		{
			name:  "trip-plan",
			title: "Tokyo Adventure - 7 Day Itinerary",
			content: "# Tokyo Adventure - 7 Day Itinerary\n\n" +
				"## Day 1 - Arrival & Shinjuku\n" +
				"- Arrive at Narita Airport, take Narita Express to Shinjuku\n" +
				"- Check into hotel near Shinjuku Station\n" +
				"- Evening: explore Omoide Yokocho (Piss Alley) for yakitori\n" +
				"- **Budget estimate:** 15,000 yen transport, 25,000 yen hotel\n\n" +
				"## Budget Overview\n" +
				"| Category | Cost (yen) | Notes |\n" +
				"|----------|------------|-------|\n" +
				"| Flights | 120,000 | Round trip from NYC |\n" +
				"| Hotels (6 nights) | 150,000 | Mid-range business hotels |\n" +
				"| Food | 60,000 | 3,000/day average |\n" +
				"| **Total** | **375,000** | ~$2,500 USD |\n\n" +
				"## Important Tips\n" +
				"- Get a Welcome Suica card at the airport\n" +
				"- Download Google Translate for menus",
		},
		{
			name:  "business-plan",
			title: "EcoBloom - Vertical Farming SaaS",
			content: "# EcoBloom - Vertical Farming SaaS\n\n" +
				"## Executive Summary\n" +
				"EcoBloom provides AI-powered monitoring and automation software for vertical farms.\n\n" +
				"## Business Model\n" +
				"| Revenue Stream | Pricing | Target Market |\n" +
				"|----------------|---------|---------------|\n" +
				"| Basic | $99/mo | 1-2 rack farms |\n" +
				"| Pro | $299/mo | 3-10 rack farms |\n\n" +
				"## Market Opportunity\n" +
				"The vertical farming market is projected to reach **$35B by 2030**.",
		},
		{
			name:  "seo-report",
			title: "SEO Audit - Garden Supply Co",
			content: "# SEO Audit - Garden Supply Co\n\n" +
				"## Overview\n" +
				"**Score:** 62/100 - Needs Improvement\n\n" +
				"## Critical Issues\n\n" +
				"### 1. Missing Meta Descriptions\n" +
				"- 45 pages missing meta descriptions\n" +
				"- **Impact:** Google auto-generates snippets, reducing CTR\n\n" +
				"### 2. Slow Page Speed\n" +
				"| Metric | Current | Target |\n" +
				"|--------|---------|--------|\n" +
				"| LCP | 4.2s | <2.5s |\n" +
				"| FID | 150ms | <100ms |\n\n" +
				"## Keyword Recommendations\n" +
				"- organic garden soil - volume 4,500/mo\n" +
				"- raised garden bed kits - volume 3,200/mo\n\n" +
				"## Action Items\n" +
				"1. Fix all meta descriptions (estimated time: 4 hours)\n" +
				"2. Optimize images and enable lazy loading",
		},
		{
			name:  "security-report",
			title: "Security Assessment - FinanceApp v3.2",
			content: "# Security Assessment - FinanceApp v3.2\n\n" +
				"## Severity Overview\n" +
				"| Severity | Count | Description |\n" +
				"|----------|-------|-------------|\n" +
				"| Critical | 2 | Immediate remediation required |\n" +
				"| High | 4 | Must fix within 30 days |\n\n" +
				"## Critical Findings\n\n" +
				"### C-001: SQL Injection in User Search\n" +
				"The search parameter is directly interpolated into SQL queries.\n" +
				"**Remediation:** Use parameterized queries.\n\n" +
				"### C-002: JWT Secret Hardcoded\n" +
				"JWT signing secret is hardcoded in source code.\n" +
				"**Remediation:** Use environment variables with a vault service.\n\n" +
				"## Code Example\n\n" +
				"```\n" +
				`db.Query("SELECT * FROM users WHERE name = '" + input + "'")` + "\n" +
				"```\n\n" +
				"## High Findings\n" +
				"### H-001: Missing Rate Limiting on Login\n" +
				"- 500 login attempts/minute possible\n" +
				"- **Fix:** implement rate limiting",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			path, err := generatePDF(tt.title, tt.content, tt.name+".pdf")
			if err != nil {
				t.Fatalf("generatePDF failed: %v", err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatalf("output file stat failed: %v", err)
			}
			if info.Size() == 0 {
				t.Fatal("generated PDF is empty")
			}
			fmt.Printf("  %s - %s (%d KB)\n", tt.name, path, info.Size()/1024)
		})
	}
}
