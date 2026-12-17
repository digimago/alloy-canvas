// Deprecated standard library functions: Alloy grouped its functions into
// namespaces (string., sys., array., encoding., convert.); the old names still
// work but are deprecated. Each new name is the same function, so updating is
// a plain rename the server does in one undo step.
import type { Problem } from './api';

export const isDeprecation = (p: Problem) => p.code === 'deprecated-stdlib' && !!p.fix;

/** The Alloy documentation page of a function's namespace, for the catalog's Alloy version. */
export function stdlibDocsUrl(name: string, alloy: string): string {
  const m = /^v?(\d+)\.(\d+)/.exec(alloy);
  const ns = name.split('.')[0];
  return `https://grafana.com/docs/alloy/${m ? `v${m[1]}.${m[2]}` : 'latest'}/reference/stdlib/${ns}/`;
}

/** The distinct renames in a list of problems, in order: split → string.split. */
function renames(problems: Problem[]): { old: string; new: string; count: number }[] {
  const out = new Map<string, { old: string; new: string; count: number }>();
  for (const p of problems) {
    if (!p.fix) continue;
    const r = out.get(p.fix.old) ?? { ...p.fix, count: 0 };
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
          <code>{first.old}</code> is an old name for <code>{first.new}</code>
          {first.count > 1 ? ` (used ${first.count} times here)` : ''}. Alloy still runs it, but it is deprecated and may be removed.
        </div>
      ) : (
        <div>
          Old function names, deprecated in Alloy:{' '}
          {rs.map((r, i) => (
            <span key={r.old}>
              {i > 0 && ', '}
              <code>{r.old}</code> → <code>{r.new}</code>
            </span>
          ))}
          .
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
