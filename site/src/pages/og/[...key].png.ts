// Each page's Open Graph image, /og/<path>.png, built at build time
// (src/og.ts). src/route-data.ts points og:image and twitter:image at it.
import type { APIRoute, GetStaticPaths } from 'astro'
import { ogImage, ogPages, type OgPage } from '../../og'

export const getStaticPaths = (async () =>
  (await ogPages()).map((page) => ({ params: { key: page.key }, props: { page } }))) satisfies GetStaticPaths

export const GET: APIRoute = ({ props }) =>
  new Response(ogImage((props as { page: OgPage }).page), { headers: { 'Content-Type': 'image/png' } })
