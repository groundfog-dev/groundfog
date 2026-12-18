// Takes the README's Web console screenshot, light and dark, of a running
// Instance that docs/demo/main.tf was applied to (just demo, #1472). It is
// one image of three pages, one above the other: the bucket's, the Cloud SQL
// instance's and the GKE cluster's.
//
//   node scripts/demo-screenshot.ts <console URL> <project> <out dir>
import path from 'node:path'

import { chromium } from '@playwright/test'

const [consoleURL, project, outDir] = process.argv.slice(2)
if (!consoleURL || !project || !outDir) {
  console.error('usage: node scripts/demo-screenshot.ts <console URL> <project> <out dir>')
  process.exit(2)
}

// Each page, and the resource it must list before it is taken.
const pages = [
  { path: 'gcs', resource: 'demo-assets' },
  { path: 'sql', resource: 'demo-db' },
  { path: 'gke', resource: 'demo-apps' },
]
const width = 1000
const height = 372

const browser = await chromium.launch()
try {
  for (const colorScheme of ['light', 'dark'] as const) {
    const context = await browser.newContext({
      colorScheme,
      viewport: { width, height },
      deviceScaleFactor: 2,
      locale: 'en-US',
      timezoneId: 'UTC',
    })
    await context.addInitScript(() => {
      localStorage.setItem(
        'groundfog-console-prefs',
        JSON.stringify({ state: { sidebarCollapsed: true }, version: 0 }),
      )
    })
    const shots: string[] = []
    for (const p of pages) {
      const page = await context.newPage()
      const url = new URL(p.path, consoleURL)
      url.searchParams.set('project', project)
      await page.goto(url.href)
      await page.getByRole('cell', { name: p.resource }).first().waitFor()
      const png = await page.screenshot({ animations: 'disabled' })
      shots.push(png.toString('base64'))
      await page.close()
    }
    // A page of its own, as the console's CSP refuses data: images.
    const sheet = await browser.newPage({
      viewport: { width: width + 2, height },
      deviceScaleFactor: 2,
    })
    const border = colorScheme === 'light' ? '#d1d9e0' : '#3d444d'
    await sheet.setContent(
      `<style>
        body { margin: 0; display: grid; gap: 16px }
        img { display: block; width: ${width}px; border: 1px solid ${border}; border-radius: 10px }
      </style>` + shots.map((s) => `<img src="data:image/png;base64,${s}">`).join(''),
    )
    await sheet.screenshot({
      path: path.join(outDir, `console-${colorScheme}.png`),
      fullPage: true,
      omitBackground: true,
    })
    await sheet.close()
    await context.close()
  }
} finally {
  await browser.close()
}
