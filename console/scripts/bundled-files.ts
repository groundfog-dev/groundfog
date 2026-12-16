// The files whose code ships in the bundle, for the Third-party notices
// (ADR 0105): `just notices` finds each one's package and its licence. They
// go to bundled-files.json, outside dist/, whose files are all embedded in
// the binary.
import { readFileSync, realpathSync, writeFileSync } from 'node:fs'
import { createRequire } from 'node:module'
import path from 'node:path'

import type { Plugin } from 'vite'

// The packages an `@import 'pkg'` or `@plugin 'pkg'` in a stylesheet names.
// Tailwind inlines them itself, so the bundler never lists them.
const cssPackage = /@(?:import|plugin)\s+(?:url\()?['"]((?:@[\w.-]+\/)?[\w-][\w.-]*)/g

export function bundledFiles(): Plugin {
  let root = ''
  const inPackage = (name: string) =>
    path.join(realpathSync(path.join(root, 'node_modules', name)), 'package.json')

  // The file on disk that a module's code comes from. The bundler and Vite
  // add helpers of their own, as virtual modules. Any other virtual module
  // keeps its name, which `just notices` refuses.
  const onDisk = (id: string) => {
    if (id.startsWith('\0vite/')) return inPackage('vite')
    if (id.startsWith('\0rolldown/')) {
      return createRequire(inPackage('vite')).resolve('rolldown/package.json')
    }
    return id.startsWith('\0') ? id : id.replace(/\?.*$/, '')
  }

  return {
    name: 'groundfog:bundled-files',
    apply: 'build',
    configResolved(config) {
      root = config.root
    },
    writeBundle(_options, bundle) {
      const files = new Set<string>()
      for (const output of Object.values(bundle)) {
        if (output.type === 'asset') {
          for (const name of output.originalFileNames) files.add(path.resolve(root, name))
          continue
        }
        for (const [id, { renderedLength }] of Object.entries(output.modules)) {
          const file = onDisk(id)
          const css = file.endsWith('.css')
          // A module with no code left was tree-shaken away, except for
          // CSS, whose code is in an asset.
          if (renderedLength === 0 && !css) continue
          files.add(file)
          if (!css) continue
          for (const [, name] of readFileSync(file, 'utf8').matchAll(cssPackage)) {
            if (name) files.add(inPackage(name))
          }
        }
      }
      // Everything else is groundfog's own source.
      const thirdParty = [...files]
        .filter((file) => file.startsWith('\0') || file.includes('node_modules'))
        .map((file) =>
          file.startsWith('\0') ? file : path.relative(root, file).replaceAll(path.sep, '/'),
        )
        .sort()
      writeFileSync(
        path.join(root, 'bundled-files.json'),
        `${JSON.stringify(thirdParty, null, 2)}\n`,
      )
    },
  }
}
