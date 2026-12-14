// What is wrong with a regular expression, in plain words, with the spot in
// the pattern marked. Used by the tester and under regex fields in the inspector.
import { useEffect, useState } from 'react';
import { decodeString, testRegex, type RegexResult, type RegexTarget } from './regex';

export function RegexProblemView({ pattern, result }: { pattern: string; result: RegexResult }) {
  const p = result.problem;
  if (!p) return <div className="rx-error mono">{result.error}</div>;
  const span = p.span && p.span.to <= pattern.length ? p.span : undefined;
  return (
    <div className="rx-error rx-problem" role="alert">
      <div className="rx-problem-what">{p.what}</div>
      {span && (
        <div className="rx-problem-at mono" aria-label="Where in the expression">
          {pattern.slice(0, span.from)}
          <mark>{pattern.slice(span.from, span.to) || ' '}</mark>
          {pattern.slice(span.to)}
        </div>
      )}
      {p.hint && <div className="rx-problem-hint">{p.hint}</div>}
      <details className="rx-problem-raw">
        <summary>Message from Go</summary>
        <span className="mono">{result.error}</span>
      </details>
    </div>
  );
}

/** Checks a regex field's value as it is in the file and explains what is wrong, if anything. */
export function RegexFieldCheck({ target }: { target: RegexTarget }) {
  const pattern = decodeString(target.text);
  const [result, setResult] = useState<RegexResult | null>(null);
  useEffect(() => {
    if (pattern === null) return;
    const ctl = new AbortController();
    const t = setTimeout(() => {
      testRegex(pattern, target.kind.mode, [], undefined, ctl.signal)
        .then((r) => setResult(r))
        .catch(() => undefined);
    }, 150);
    return () => {
      clearTimeout(t);
      ctl.abort();
    };
  }, [pattern, target.kind.mode]);
  if (pattern === null || !result) return null;
  if (!result.error && !result.warnings?.length) return null;
  return (
    <div className="field-check">
      {result.error && <RegexProblemView pattern={pattern} result={result} />}
      {result.warnings?.map((w) => (
        <div key={w} className="rx-warning">
          {w}
        </div>
      ))}
    </div>
  );
}
