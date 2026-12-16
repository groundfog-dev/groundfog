// The sitemap's <lastmod> dates: for each page, the last commit that
// touched the file it is written in, whether under site/ or, for the
// release notes and the community files, elsewhere in the repository.
//
// Search engines ignore lastmod on a site whose dates are wrong, so a date
// git can't give is left out: in a shallow clone every file seems to date
// from the one commit it holds. The site workflow and CI's site job check
// out the full history, and internal/devtool's TestSiteSitemapDates fails
// on a page without a date.
import { execFileSync } from 'node:child_process'
import { rendered, repoRoot } from './repo-links.mjs'

const docs = 'site/src/content/docs/'
const releaseNotes = 'docs/releases/'

/** @param {string[]} args */
const git = (...args) =>
  execFileSync('git', args, { cwd: repoRoot, encoding: 'utf8', maxBuffer: 64 << 20, stdio: ['ignore', 'pipe', 'ignore'] })

/**
 * The date of the last commit to each file a page is written in, by path
 * from the repository root; empty without the full git history.
 * @returns {Map<string, string>}
 */
function commitDates() {
  const dates = new Map()
  try {
    if (git('rev-parse', '--is-shallow-repository').trim() !== 'false') return dates
    // Newest first: a "@<date>" line for each commit, then its files.
    const log = git('log', '--format=@%cI', '--name-only', '--', docs, releaseNotes, ...Object.keys(rendered))
    let date = ''
    for (const line of log.split('\n')) {
      if (line.startsWith('@')) date = line.slice(1)
      else if (line && !dates.has(line)) dates.set(line, date)
    }
  } catch {
    // No git, or not a clone, such as a source archive.
  }
  return dates
}

const community = new Map(Object.entries(rendered).map(([file, url]) => [url, file]))

/** @type {Map<string, string> | undefined} */
let dates

/**
 * The date the page at a URL path last changed, if git knows it.
 * @param {string} pathname
 * @returns {string | undefined}
 */
export function lastmod(pathname) {
  dates ??= commitDates()
  const file = community.get(pathname)
  if (file) return dates.get(file)
  // The index of releases changes with the newest change to any of them.
  if (pathname === '/releases/') {
    return [...dates]
      .filter(([f]) => /^docs\/releases\/v[^/]*\.md$/.test(f))
      .map(([, date]) => date)
      .sort((a, b) => Date.parse(b) - Date.parse(a))[0]
  }
  const page = pathname.replace(/^\/|\/$/g, '') || 'index'
  if (page.startsWith('releases/')) return dates.get(`docs/${page}.md`)
  return dates.get(`${docs}${page}.md`) ?? dates.get(`${docs}${page}.mdx`)
}
