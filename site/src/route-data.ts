// Starlight route middleware (#1327): the Open Graph and Twitter image of
// every page, an og:title that follows a page's own <title>, the home
// page's og:type, and no canonical URL on the 404 page.
import { defineRouteMiddleware } from '@astrojs/starlight/route-data'
import { ogHeight, ogKey, ogPages, ogWidth } from './og'

let keys: Promise<Set<string>> | undefined

// The suffix Starlight puts after a page's title.
const suffix = ' | groundfog'

export const onRequest = defineRouteMiddleware(async (context) => {
  keys ??= ogPages().then((pages) => new Set(pages.map((p) => p.key)))
  const head = context.locals.starlightRoute.head
  const image = new URL(`/og/${ogKey(context.url.pathname, await keys)}.png`, context.site).href

  // A page may set its own <title> in its frontmatter's head (the home
  // page and the Product pages do, #1305 1 and 2); og:title follows it.
  const title = head.find((t) => t.tag === 'title')?.content
  const ogTitle = head.find((t) => t.tag === 'meta' && t.attrs?.property === 'og:title')
  if (title && ogTitle?.attrs) {
    ogTitle.attrs.content = title.endsWith(suffix) ? title.slice(0, -suffix.length) : title
  }

  // Starlight calls every page an article.
  const ogType = head.find((t) => t.tag === 'meta' && t.attrs?.property === 'og:type')
  if (context.url.pathname === '/' && ogType?.attrs) ogType.attrs.content = 'website'

  // Pages serves the 404 page for every path without a file, so it is no
  // address's canonical page.
  if (/^\/404(\.html|\/)?$/.test(context.url.pathname)) {
    const canonical = head.findIndex((t) => t.tag === 'link' && t.attrs?.rel === 'canonical')
    if (canonical >= 0) head.splice(canonical, 1)
  }

  head.push(
    { tag: 'meta', attrs: { property: 'og:image', content: image } },
    { tag: 'meta', attrs: { property: 'og:image:width', content: String(ogWidth) } },
    { tag: 'meta', attrs: { property: 'og:image:height', content: String(ogHeight) } },
    { tag: 'meta', attrs: { property: 'og:image:type', content: 'image/png' } },
    { tag: 'meta', attrs: { name: 'twitter:image', content: image } },
  )
})
