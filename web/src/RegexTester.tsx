// The Test tab of the code panel: try an expression field on sample log lines.
// The sample stays in the browser (in memory); only the lines being tested are
// sent to the local server, which runs them with Go's regexp and keeps nothing.
import { useEffect, useMemo, useRef, useState } from 'react';
import { SampleEditor, sampleLines } from './Sample';
import { decodeString, encodeString, MAX_LINES, testRegex, type LineResult, type RegexResult, type RegexTarget } from './regex';
import { RegexProblemView } from './RegexProblem';

const SHOWN_LINES = 500;
const SHOWN_CHARS = 1000;
const GROUP_COLORS = 6;

interface Props {
  target: RegexTarget | null;
  /** The field the tester was opened on, for when it is gone from the file. */
  label: string;
  sample: string;
  onSample: (text: string) => void;
  readOnly: boolean;
  onApply: (pattern: string, replacement?: string) => void;
  /** Switch to running the sample through the whole loki.process block. */
  onRunPipeline?: () => void;
  onClose: () => void;
}

/** The line with the match and its groups marked; offsets are UTF-16, as the server sends them. */
function Painted({ line, lr }: { line: string; lr: LineResult }) {
  const text = line.length > SHOWN_CHARS ? line.slice(0, SHOWN_CHARS) : line;
  const cls = new Array<number>(text.length).fill(-1);
  const fill = (from: number, to: number, v: number) => {
    for (let i = from; i < Math.min(to, text.length); i++) cls[i] = v;
  };
  for (const m of lr.matches) {
    fill(m.span.from, m.span.to, 0);
    for (const g of m.groups) if (g.span) fill(g.span.from, g.span.to, g.index);
  }
  const parts: React.ReactNode[] = [];
  let start = 0;
  for (let i = 1; i <= text.length; i++) {
    if (i < text.length && cls[i] === cls[start]) continue;
    const c = cls[start];
    const piece = text.slice(start, i);
    parts.push(c < 0 ? piece : <span key={start} className={c === 0 ? 'hl-m' : `hl-g hl-g${(c - 1) % GROUP_COLORS}`}>{piece}</span>);
    start = i;
  }
  if (line.length === 0) parts.push(<span key="empty" className="muted">(empty line)</span>);
  return (
    <>
      {parts}
      {line.length > SHOWN_CHARS && <span className="muted">… ({line.length - SHOWN_CHARS} more characters)</span>}
    </>
  );
}

export function RegexTester({ target, label, sample, onSample, readOnly, onApply, onRunPipeline, onClose }: Props) {
  const fieldPattern = target ? (decodeString(target.text) ?? '') : '';
  const fieldReplacement = target?.kind.mode === 'relabel' ? (target.replacement !== undefined ? (decodeString(target.replacement) ?? target.replacement) : '$1') : undefined;
  const [pattern, setPattern] = useState(fieldPattern);
  const [replacement, setReplacement] = useState(fieldReplacement ?? '$1');
  const [result, setResult] = useState<RegexResult | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const [onlyHits, setOnlyHits] = useState(false);
  const lines = useMemo(() => sampleLines(sample), [sample]);
  const mode = target?.kind.mode ?? 'first';

  // Follow the field when it changes in the file (after Apply, an undo or an edit elsewhere).
  const lastField = useRef(fieldPattern);
  useEffect(() => {
    if (lastField.current !== fieldPattern) setPattern(fieldPattern);
    lastField.current = fieldPattern;
  }, [fieldPattern]);
  const lastRepl = useRef(fieldReplacement);
  useEffect(() => {
    if (lastRepl.current !== fieldReplacement && fieldReplacement !== undefined) setReplacement(fieldReplacement);
    lastRepl.current = fieldReplacement;
  }, [fieldReplacement]);

  useEffect(() => {
    const ctl = new AbortController();
    const t = window.setTimeout(() => {
      testRegex(pattern, mode, lines, mode === 'relabel' ? replacement : undefined, ctl.signal)
        .then((r) => {
          setResult(r);
          setFailed(null);
        })
        .catch((e: unknown) => {
          if (!ctl.signal.aborted) setFailed(e instanceof Error ? e.message : String(e));
        });
    }, 200);
    return () => {
      ctl.abort();
      window.clearTimeout(t);
    };
  }, [pattern, replacement, mode, lines]);

  const dirty = target !== null && (pattern !== fieldPattern || (fieldReplacement !== undefined && replacement !== fieldReplacement));
  const apply = () => {
    if (!target) return;
    const repl = fieldReplacement !== undefined && replacement !== fieldReplacement ? encodeString(replacement, target.replacement) : undefined;
    onApply(encodeString(pattern, target.text), repl);
  };
  const revert = () => {
    setPattern(fieldPattern);
    if (fieldReplacement !== undefined) setReplacement(fieldReplacement);
  };

  const hits = result?.lines.filter((l) => l.matches.length > 0).length ?? 0;
  const rows = (result?.lines ?? []).map((lr, i) => ({ lr, i })).filter(({ lr }) => !onlyHits || lr.matches.length > 0);
  const named = (g: { name?: string; index: number }) => g.name || `#${g.index}`;

  return (
    <div className="rx">
      <div className="rx-head">
        <div className="rx-title">
          <span className="mono">{target ? `${target.block} › ${target.attr}` : label}</span>
          {target && <span className="muted mono"> in {target.title}</span>}
        </div>
        <button className="icon-btn" onClick={onClose} title="Close the tester">
          ✕
        </button>
      </div>
      {target ? (
        <p className="rx-means">
          {target.kind.means} Tested with Go's regular expressions (RE2), as Alloy runs them.
        </p>
      ) : (
        <p className="rx-means rx-gone">This field is no longer in the file, or is no longer a plain string. You can still try expressions; Apply is off.</p>
      )}

      <label className="rx-label" htmlFor="rx-pattern">
        Expression
      </label>
      <textarea
        id="rx-pattern"
        className={`rx-input mono ${result?.error ? 'rx-bad' : ''}`}
        value={pattern}
        spellCheck={false}
        rows={Math.min(6, Math.max(2, Math.ceil(pattern.length / 70)))}
        onChange={(e) => setPattern(e.target.value)}
        onKeyDown={(e) => {
          if (e.key === 'Enter' && (e.metaKey || e.ctrlKey) && dirty && !readOnly && !result?.error) {
            e.preventDefault();
            apply();
          }
        }}
      />
      <p className="rx-note">Without quotes or backticks: the app adds them when it writes the expression.</p>
      {result?.error && <RegexProblemView pattern={pattern} result={result} />}
      {result?.warnings?.map((w) => (
        <div key={w} className="rx-warning">
          {w}
        </div>
      ))}
      {mode === 'relabel' && (
        <>
          <label className="rx-label" htmlFor="rx-repl">
            Replacement
          </label>
          <input id="rx-repl" className="rx-input mono" value={replacement} spellCheck={false} onChange={(e) => setReplacement(e.target.value)} />
        </>
      )}
      {result && result.groups.length > 0 && (
        <div className="rx-legend">
          {result.groups.map((g, i) => (
            <span key={i} className={`rx-chip hl-g${i % GROUP_COLORS}`}>
              {named({ name: g, index: i + 1 })}
            </span>
          ))}
        </div>
      )}
      <div className="rx-actions">
        <button className="btn btn-primary" disabled={!dirty || readOnly || !target || !!result?.error} onClick={apply} title="Write the expression into the file (⌘↩)">
          Apply
        </button>
        <button className="btn" disabled={!dirty} onClick={revert} title="Back to what is in the file">
          Revert
        </button>
        {readOnly && <span className="muted">read-only</span>}
      </div>

      <SampleEditor
        sample={sample}
        onSample={onSample}
        notes={
          <>
            {target?.source && (
              <p className="rx-note">
                This stage reads the extracted field <span className="mono">{target.source}</span>, not the log line: use values of that field as the sample.
              </p>
            )}
            {mode === 'relabel' && <p className="rx-note">One value per line: the values of source_labels, joined with ";" (the default separator).</p>}
          </>
        }
      />

      {onRunPipeline && (
        <p className="rx-note">
          <button className="link" onClick={onRunPipeline}>
            Run the sample through the whole loki.process →
          </button>{' '}
          to see what every stage does with it.
        </p>
      )}
      {failed && <div className="rx-error">Could not test: {failed}</div>}
      {result && !result.error && lines.length > 0 && (
        <>
          <div className="rx-summary">
            <strong>
              {hits} of {result.lines.length}
            </strong>{' '}
            line{result.lines.length === 1 ? '' : 's'}: {target?.kind.hit ?? 'match'}
            {result.clipped && <span className="muted"> (only the first {MAX_LINES} lines are tested)</span>}
            <span className="rx-spacer" />
            <label className="rx-only">
              <input type="checkbox" checked={onlyHits} onChange={(e) => setOnlyHits(e.target.checked)} /> only lines that match
            </label>
          </div>
          <ol className="rx-results">
            {rows.slice(0, SHOWN_LINES).map(({ lr, i }) => (
              <li key={i} className={lr.matches.length ? 'rx-hit' : 'rx-miss'}>
                <span className="rx-no mono">{i + 1}</span>
                <div className="rx-line">
                  <div className="mono rx-text">
                    <Painted line={lines[i] ?? ''} lr={lr} />
                  </div>
                  {lr.matches.length > 0 && (
                    <div className="rx-groups">
                      {mode === 'all' && lr.matches.length > 1 && <span className="muted">{lr.matches.length} matches</span>}
                      {lr.matches[0].groups.map((g) => (
                        <span key={g.index} className={`rx-chip hl-g${(g.index - 1) % GROUP_COLORS} ${g.span ? '' : 'rx-unset'}`} title={g.span ? undefined : 'This group took no part in the match'}>
                          {named(g)} = <span className="mono">{g.span ? JSON.stringify(g.value) : '–'}</span>
                        </span>
                      ))}
                      {lr.replaced !== undefined && (
                        <span className="rx-replaced">
                          → <span className="mono">{JSON.stringify(lr.replaced)}</span>
                        </span>
                      )}
                    </div>
                  )}
                </div>
              </li>
            ))}
          </ol>
          {rows.length > SHOWN_LINES && <p className="rx-note">Showing the first {SHOWN_LINES} of {rows.length} lines.</p>}
        </>
      )}
    </div>
  );
}
