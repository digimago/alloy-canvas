// Alloy's standard library as the server describes it (/api/stdlib), loaded
// once at start. Used to tell a function call apart from plain text.
import { fetchStdlib, type StdlibFunc } from './api';

const byName = new Map<string, StdlibFunc>();

/** A function of the standard library by name (old names included), once loaded. */
export const stdlibFunc = (name: string) => byName.get(name);

/**
 * The function's section in the Alloy documentation, for the catalog's Alloy version:
 * string.split → …/reference/stdlib/string/#stringsplit. An old name links to its new one.
 */
export function stdlibDocsUrl(name: string, alloy: string): string {
  const fn = byName.get(name)?.deprecated ?? name;
  const m = /^v?(\d+)\.(\d+)/.exec(alloy);
  const base = `https://grafana.com/docs/alloy/${m ? `v${m[1]}.${m[2]}` : 'latest'}/reference/stdlib`;
  const dot = fn.indexOf('.');
  if (dot < 0) return `${base}/${fn}/`; // coalesce, json_path: a page each
  const anchor = fn === 'convert.nonsensitive' ? 'nonsensitive' : fn.replace('.', '').toLowerCase();
  return `${base}/${fn.slice(0, dot)}/#${anchor}`;
}

export async function loadStdlib(): Promise<void> {
  for (const f of await fetchStdlib()) byName.set(f.name, f);
}

const CALL = /^\s*([A-Za-z_]\w*(?:\.[A-Za-z_]\w*)*)\s*\(([\s\S]*)\)\s*$/;

/**
 * The function when text is a call of a standard library function, such as
 * string.split(sys.env("X"), ","): typed into a text field, it is meant as an
 * expression, not as that text.
 */
export function stdlibCall(text: string): StdlibFunc | undefined {
  const m = CALL.exec(text);
  if (!m) return undefined;
  const f = byName.get(m[1]);
  if (!f) return undefined;
  // The parentheses must pair up (outside strings), or it is not one call.
  let depth = 0;
  let quote = '';
  for (let i = 0; i < text.length; i++) {
    const c = text[i];
    if (quote) {
      if (c === '\\' && quote === '"') i++;
      else if (c === quote) quote = '';
    } else if (c === '"' || c === '`') quote = c;
    else if (c === '(') depth++;
    else if (c === ')' && --depth < 0) return undefined;
  }
  return depth === 0 && !quote ? f : undefined;
}
