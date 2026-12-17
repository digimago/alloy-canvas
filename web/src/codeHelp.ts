// Hover help in the code panel: what a standard library function does (with
// its section in the Alloy docs), and what is wrong at an underlined spot,
// with the fix as a button that edits the text in place.
import { hoverTooltip, tooltips, type EditorView, type Tooltip } from '@codemirror/view';
import type { Problem } from './api';
import { stdlibDocsUrl, stdlibFunc } from './stdlib';

export interface HelpContext {
  /** Where the help is shown: outside the code panel, whose edges would cut it off, inside the app's theme. */
  parent: HTMLElement;
  /** The Alloy version of the catalog, for docs links. */
  alloy: () => string;
  /** Problems under pos, with their current place in the text (they move while typing). */
  problemsAt: (view: EditorView, pos: number) => { problem: Problem; from: number; to: number }[];
  /** Whether the text is as the server last analyzed it: fixes are offered only then. */
  inSync: (view: EditorView) => boolean;
  /** Write the text now (one undo step), after a fix. */
  save: () => void;
}

const NAME = /[A-Za-z0-9_.]/;

/** The dotted name at pos when it is called (followed by "("): its span and text. */
function calledNameAt(view: EditorView, pos: number): { from: number; to: number; name: string } | null {
  const line = view.state.doc.lineAt(pos);
  const text = line.text;
  let a = pos - line.from;
  let b = a;
  while (a > 0 && NAME.test(text[a - 1])) a--;
  while (b < text.length && NAME.test(text[b])) b++;
  if (a === b) return null;
  const name = text.slice(a, b).replace(/^\.+|\.+$/g, '');
  if (!/^\s*\(/.test(text.slice(b))) return null;
  return { from: line.from + a, to: line.from + b, name };
}

function el<K extends keyof HTMLElementTagNameMap>(tag: K, cls?: string, text?: string): HTMLElementTagNameMap[K] {
  const e = document.createElement(tag);
  if (cls) e.className = cls;
  if (text !== undefined) e.textContent = text;
  return e;
}

function fixButton(label: string, run: () => void): HTMLButtonElement {
  const b = el('button', 'cm-help-fix', label);
  b.type = 'button';
  // mousedown: the tooltip closes before a click would land.
  b.addEventListener('mousedown', (e) => {
    e.preventDefault();
    run();
  });
  return b;
}

export function codeHelp(ctx: HelpContext) {
  return [tooltips({ parent: ctx.parent }), hoverTooltip(
    (view, pos): Tooltip | null => {
      const problems = ctx.problemsAt(view, pos);
      const called = calledNameAt(view, pos);
      const fn = called ? stdlibFunc(called.name) : undefined;
      if (problems.length === 0 && !fn) return null;
      const from = Math.min(...problems.map((p) => p.from), fn ? called!.from : Infinity);
      const to = Math.max(...problems.map((p) => p.to), fn ? called!.to : -Infinity);
      return {
        pos: from,
        end: to,
        create: () => {
          const dom = el('div', 'cm-help');
          for (const { problem: p, from: pf } of problems) {
            const box = el('div', `cm-help-problem ${p.severity}`);
            box.append(el('div', undefined, p.message));
            const edit = p.fix?.edit;
            if (edit && !view.state.readOnly) {
              const label = p.fix?.label ?? (p.fix?.new ? `Use ${p.fix.new}` : 'Fix');
              if (ctx.inSync(view)) {
                // The problem may have moved with typing elsewhere: shift the edit along.
                const shift = pf - p.range.from;
                box.append(
                  fixButton(label, () => {
                    view.dispatch({ changes: { from: edit.from + shift, to: edit.to + shift, insert: edit.text }, userEvent: 'input' });
                    ctx.save();
                  }),
                );
              } else {
                box.append(el('div', 'cm-help-muted', 'Saving your typing first; hover again to fix.'));
              }
            }
            dom.append(box);
          }
          if (fn && called) {
            const box = el('div', 'cm-help-fn');
            const sig = el('div', 'cm-help-sig');
            sig.append(el('b', undefined, fn.deprecated ? fn.name : fn.name), `(${fn.params.join(', ')})${fn.list ? ' → list' : ''}`);
            box.append(sig, el('div', undefined, fn.doc));
            if (fn.deprecated && !problems.some((p) => p.problem.code === 'deprecated-stdlib')) {
              box.append(el('div', 'cm-help-muted', `Deprecated: the new name is ${fn.deprecated}.`));
            }
            if (fn.experimental) box.append(el('div', 'cm-help-muted', 'Experimental: Alloy needs --stability.level=experimental for it.'));
            const link = el('a', 'cm-help-link', `${fn.deprecated ?? fn.name} in the Alloy docs ↗`);
            link.href = stdlibDocsUrl(fn.name, ctx.alloy());
            link.target = '_blank';
            link.rel = 'noreferrer';
            box.append(link);
            dom.append(box);
          }
          return { dom };
        },
      };
    },
    { hoverTime: 250 },
  )];
}
