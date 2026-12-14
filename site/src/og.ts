// Open Graph images (#1305 7, #1327): one 1200×630 PNG per page, built at
// build time from the tile mark, the page's title and groundfog.dev.
//
// The image is an SVG drawn here and rendered by resvg (@resvg/resvg-js,
// MPL-2.0), with the Go fonts (BSD-3-Clause, src/og/fonts/LICENSE; copied
// from golang.org/x/image v0.49.0, font/gofont/ttfs) and no
// system fonts, so every machine renders the same PNG. sharp, whose
// libvips is LGPL-3.0, stays out (pnpm-workspace.yaml).
import { Resvg, type ResvgRenderOptions } from '@resvg/resvg-js'
import { getCollection } from 'astro:content'
import path from 'node:path'
import { productName, releases } from './releases'

export const ogWidth = 1200
export const ogHeight = 630

// The build runs in site/, as `pnpm build` and `just site` run it.
const fonts = ['Go-Regular.ttf', 'Go-Bold.ttf'].map((f) => path.resolve('src/og/fonts', f))

const options: ResvgRenderOptions = {
  font: { fontFiles: fonts, loadSystemFonts: false, defaultFontFamily: 'Go' },
  fitTo: { mode: 'original' },
}

// The sidebar's section names, for the line above the title.
const sections: Record<string, string> = {
  'get-started': 'Get started',
  guides: 'Guides',
  reference: 'Reference',
  concepts: 'Concepts',
  project: 'Project',
  releases: 'Releases',
}

export interface OgPage {
  /** The page's path without slashes at either end; "index" for the home page. */
  key: string
  title: string
  section: string
}

/** Every page that gets an image: the docs, the release notes and the community files. */
export async function ogPages(): Promise<OgPage[]> {
  const pages: OgPage[] = []
  for (const entry of await getCollection('docs')) {
    const key = entry.id
    pages.push({ key, title: key === 'index' ? 'A local emulator for Google Cloud' : entry.data.title, section: section(key) })
  }
  pages.push({ key: 'releases', title: 'Releases', section: 'Project' })
  for (const r of await releases()) {
    pages.push({ key: `releases/${r.id}`, title: `${productName(r)} ${r.id}`, section: 'Releases' })
  }
  for (const entry of await getCollection('community')) {
    const title = entry.body?.match(/^# (.+)$/m)?.[1] ?? entry.id
    pages.push({ key: `project/${entry.id}`, title, section: 'Project' })
  }
  return pages
}

/** The image's key for a page's URL path; pages with none, such as the 404 page, use the home page's. */
export function ogKey(pathname: string, keys: Set<string>): string {
  const key = pathname.replace(/^\/+|\/+$/g, '').replace(/\.html$/, '') || 'index'
  return keys.has(key) ? key : 'index'
}

function section(key: string): string {
  if (key === 'index') return 'groundfog'
  const [top = '', sub = ''] = key.split('/')
  const name = sections[top] ?? ''
  if (top === 'guides' && sub) return `${name} · ${sub.charAt(0).toUpperCase()}${sub.slice(1)}`
  return name
}

function escape(s: string): string {
  return s.replace(/&/g, '&amp;').replace(/</g, '&lt;').replace(/>/g, '&gt;').replace(/"/g, '&quot;')
}

// width measures a line of bold text by rendering it.
function width(text: string, size: number): number {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="4000" height="${size * 2}"><text x="0" y="${size}" font-family="Go" font-weight="bold" font-size="${size}">${escape(text)}</text></svg>`
  const box = new Resvg(svg, options).getBBox()
  return box ? box.x + box.width : 0
}

// wrap breaks text into lines no wider than max, at spaces.
function wrap(text: string, size: number, max: number): string[] {
  const lines: string[] = []
  let line = ''
  for (const word of text.split(/\s+/)) {
    const next = line ? `${line} ${word}` : word
    if (line && width(next, size) > max) {
      lines.push(line)
      line = word
    } else {
      line = next
    }
  }
  if (line) lines.push(line)
  return lines
}

// The tile mark, docs/brand/logo-tile.svg, drawn at 112px.
const tile = `<g transform="translate(80 72) scale(1.75)">
  <rect width="64" height="64" rx="14" fill="#0f766e"/>
  <g fill="none" stroke="#fff" stroke-width="5" stroke-linecap="round">
    <path d="M14 20c6-4 12 4 18 0s12-4 18 0" opacity=".55"/>
    <path d="M12 30c6-4 12 4 20 0s14-4 20 0" opacity=".8"/>
    <path d="M14 40c6-4 12 4 18 0s12-4 18 0"/>
  </g>
  <rect x="11" y="47" width="42" height="5" rx="2.5" fill="#fff"/>
</g>`

/** The page's Open Graph image, as PNG bytes. */
export function ogImage(page: OgPage): Uint8Array {
  const max = ogWidth - 160
  let size = 72
  let lines = wrap(page.title, size, max)
  while (lines.length > 3 && size > 44) {
    size -= 8
    lines = wrap(page.title, size, max)
  }
  const lead = Math.round(size * 1.18)
  const top = 330 - ((lines.length - 1) * lead) / 2
  const title = lines
    .map((l, i) => `<text x="80" y="${top + i * lead}" font-size="${size}" font-weight="bold" fill="#134e4a">${escape(l)}</text>`)
    .join('\n')
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="${ogWidth}" height="${ogHeight}" viewBox="0 0 ${ogWidth} ${ogHeight}">
<defs><linearGradient id="bg" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="#f0fdfa"/><stop offset="1" stop-color="#ccfbf1"/></linearGradient></defs>
<rect width="${ogWidth}" height="${ogHeight}" fill="url(#bg)"/>
${tile}
<text x="220" y="143" font-family="Go" font-size="36" fill="#0f766e">${escape(page.section)}</text>
<g font-family="Go">${title}</g>
<text x="80" y="560" font-family="Go" font-size="36" font-weight="bold" fill="#0f766e">groundfog.dev</text>
<rect y="${ogHeight - 16}" width="${ogWidth}" height="16" fill="#0f766e"/>
</svg>`
  return new Resvg(svg, options).render().asPng()
}
