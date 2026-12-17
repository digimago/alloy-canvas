// Alloy's standard library as the server describes it (/api/stdlib), loaded
// once at start. Used to tell a function call apart from plain text.
import { fetchStdlib, type StdlibFunc } from './api';

const byName = new Map<string, StdlibFunc>();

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
