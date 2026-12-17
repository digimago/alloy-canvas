// Deprecated standard library functions: Alloy grouped its functions into
// namespaces (string., sys., array., encoding., convert.); the old names still
// work but are deprecated. Each new name is the same function, so updating is
// a plain rename the server does in one undo step.
import type { Op, Problem } from './api';

type Rename = { old: string; new: string };
export const isDeprecation = (p: Problem): p is Problem & { fix: Rename } => p.code === 'deprecated-stdlib' && !!p.fix?.old && !!p.fix.new;
/** Hints about function calls that are shown under their field: quoted calls, argument counts, lists in lists. */
export const isFieldHint = (p: Problem) => p.code === 'quoted-call' || p.code === 'arg-count' || p.code === 'list-in-list';

/** The Alloy documentation page of a function's namespace, for the catalog's Alloy version. */
export function stdlibDocsUrl(name: string, alloy: string): string {
  const m = /^v?(\d+)\.(\d+)/.exec(alloy);
  const ns = name.split('.')[0];
  return `https://grafana.com/docs/alloy/${m ? `v${m[1]}.${m[2]}` : 'latest'}/reference/stdlib/${ns}/`;
}

/** The distinct renames in a list of problems, in order: split → string.split. */
function renames(problems: Problem[]): (Rename & { count: number })[] {
  const out = new Map<string, Rename & { count: number }>();
  for (const p of problems) {
    if (!isDeprecation(p)) continue;
    const r = out.get(p.fix.old) ?? { old: p.fix.old, new: p.fix.new, count: 0 };
    r.count++;
    out.set(p.fix.old, r);
  }
  return [...out.values()];
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`;

/** Under a field: what is old, what it is called now, and a button that renames it. */
export function FieldDeprecations({ problems, alloy, editable, onUpdate }: { problems: Problem[]; alloy: string; editable: boolean; onUpdate: () => void }) {
  if (problems.length === 0) return null;
  const rs = renames(problems);
  const first = rs[0];
  return (
    <div className="deprecation" role="note">
      {rs.length === 1 ? (
        <div>
          You're using a deprecated function: <code>{first.old}</code>
          {first.count > 1 ? ` (${first.count} times here)` : ''}. Change it to <code>{first.new}</code> for future compatibility.
        </div>
      ) : (
        <div>
          You're using deprecated functions:{' '}
          {rs.map((r, i) => (
            <span key={r.old}>
              {i > 0 && ', '}
              <code>{r.old}</code> → <code>{r.new}</code>
            </span>
          ))}
          . Change them to the new names for future compatibility.
        </div>
      )}
      <div className="deprecation-actions">
        {editable && (
          <button className="deprecation-fix" onClick={onUpdate}>
            {problems.length === 1 ? `Use ${first.new}` : `Update ${plural(problems.length, 'old name', 'old names')}`}
          </button>
        )}
        <span className="muted">Same function, new name: nothing else changes.</span>
        <a href={stdlibDocsUrl(first.new, alloy)} target="_blank" rel="noreferrer">
          {first.new.split('.')[0]}.* functions
        </a>
      </div>
    </div>
  );
}

/** One line for a block or a view: how many old names, and a button to update them all. */
export function DeprecationSummary({ problems, where, editable, onUpdate }: { problems: Problem[]; where: string; editable: boolean; onUpdate: () => void }) {
  if (problems.length === 0) return null;
  return (
    <div className="deprecation deprecation-summary" role="note">
      <span>
        {plural(problems.length, 'deprecated function name', 'deprecated function names')} {where}:{' '}
        {renames(problems)
          .map((r) => `${r.old} → ${r.new}`)
          .join(', ')}
        .
      </span>
      {editable && (
        <button className="deprecation-fix" onClick={onUpdate}>
          Update all
        </button>
      )}
    </div>
  );
}

/** Under a field: hints about its function calls, each with its fix when there is one. */
export function FieldHints({ problems, editable, onFix }: { problems: Problem[]; editable: boolean; onFix: (op: Omit<Op, 'node'>) => void }) {
  if (problems.length === 0) return null;
  return (
    <>
      {problems.map((p, i) => (
        <div key={i} className={`field-hint ${p.severity}`} role="note">
          <div>{p.message}</div>
          {editable && p.fix?.label && p.fix.name && p.fix.value !== undefined && (
            <div className="deprecation-actions">
              <button className="deprecation-fix" onClick={() => onFix({ op: 'setAttr', path: p.fix!.path ?? [], name: p.fix!.name, value: p.fix!.value })}>
                {p.fix.label}
              </button>
            </div>
          )}
        </div>
      ))}
    </>
  );
}
