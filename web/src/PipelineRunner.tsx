// The Run view of the Test tab: the sample through a loki.process block and
// the loki.process blocks its forward_to leads to, run by the real alloy
// binary on the server, shown block by block and stage by stage.
import { useMemo, useState } from 'react';
import { inProject, type ModelNode } from './api';
import { SampleEditor, sampleLines } from './Sample';
import { MAX_LINES } from './regex';

interface RunEntry {
  source: number;
  line: string;
  timestamp: string;
  labels: Record<string, string>;
  metadata: Record<string, string>;
  extracted: Record<string, string>;
}
interface RunStage { name: string; line: number; entries: RunEntry[] }
interface RunBlock { node: string; title: string; file: string; line: number; from: number[]; next: string[]; stages: RunStage[] }
interface PipelineRun { blocks: RunBlock[]; error?: string; errorBlock: number; errorLine?: number; waited?: string; config: string; tookMs: number }

const LABEL_RE = /([a-zA-Z_][a-zA-Z0-9_]*)\s*=\s*"((?:[^"\\]|\\.)*)"/g;

/** Labels written as in LogQL: job="sample", service="fw". */
export function parseLabelText(text: string): Record<string, string> | null {
  const out: Record<string, string> = {};
  const rest = text.replace(LABEL_RE, (_, k: string, v: string) => {
    out[k] = JSON.parse(`"${v}"`) as string;
    return '';
  });
  return rest.replace(/[\s,{}]/g, '') === '' ? out : null;
}

async function runPipeline(path: string, node: string, labels: Record<string, string>, lines: string[]): Promise<PipelineRun> {
  const res = await fetch(inProject('/api/run'), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ path, node, labels, lines: lines.slice(0, MAX_LINES) }),
  });
  if (!res.ok) {
    const body = await res.text();
    let msg = body;
    try {
      msg = (JSON.parse(body) as { error?: string }).error ?? body;
    } catch {
      /* plain text */
    }
    throw new Error(msg.trim());
  }
  return (await res.json()) as PipelineRun;
}

type Shape = Pick<RunEntry, 'line' | 'labels' | 'metadata' | 'extracted'>;

function Chips({ kind, now, before }: { kind: 'labels' | 'metadata' | 'extracted'; now: Record<string, string>; before?: Record<string, string> }) {
  const keys = Object.keys(now).sort();
  const gone = before ? Object.keys(before).filter((k) => !(k in now)).sort() : [];
  if (keys.length === 0 && gone.length === 0) return null;
  const title = { labels: 'labels', metadata: 'structured metadata', extracted: 'extracted' }[kind];
  return (
    <div className={`run-kv run-${kind}`}>
      <span className="run-kind">{title}</span>
      {keys.map((k) => {
        const changed = before !== undefined && before[k] !== now[k];
        return (
          <span key={k} className={`run-chip ${changed ? 'run-new' : ''}`} title={changed ? (k in before! ? `was ${JSON.stringify(before![k])}` : 'added by this stage') : undefined}>
            {k}=<span className="mono">{JSON.stringify(now[k])}</span>
          </span>
        );
      })}
      {gone.map((k) => (
        <span key={k} className="run-chip run-gone" title="removed by this stage">
          {k}
        </span>
      ))}
    </div>
  );
}

export function PipelineRunner({ path, files, node, sample, onSample, labels, onLabels, onClose, onReveal }: {
  /** The opened file or folder: the run follows forward_to as it is wired there. */
  path: string;
  /** Files the code panel shows, which onReveal can go to. */
  files: string[];
  node: ModelNode | null;
  sample: string;
  onSample: (text: string) => void;
  labels: string;
  onLabels: (text: string) => void;
  onClose: () => void;
  /** Show a line of a file in the code panel. */
  onReveal: (file: string, line: number) => void;
}) {
  const [run, setRun] = useState<PipelineRun | null>(null);
  const [failed, setFailed] = useState<string | null>(null);
  const [busy, setBusy] = useState(false);
  const [at, setAt] = useState<{ block: number; stage: number } | null>(null);
  const [onlyChanged, setOnlyChanged] = useState(false);
  const lines = useMemo(() => sampleLines(sample), [sample]);
  const parsedLabels = parseLabelText(labels);
  const labelError =
    parsedLabels === null ? 'Write labels as name="value", separated by commas.' : Object.keys(parsedLabels).length === 0 ? 'Give at least one label: Loki drops streams without labels.' : null;
  const title = node ? `${node.component} "${node.label}"` : 'loki.process';

  const go = async () => {
    if (!node || !parsedLabels || labelError) return;
    setBusy(true);
    setFailed(null);
    try {
      const r = await runPipeline(path, node.id, parsedLabels, lines);
      setRun(r);
      // Keep the place when running again; else show what leaves the last block.
      setAt((a) => {
        if (a && a.block < r.blocks.length && a.stage < Math.max(1, r.blocks[a.block].stages.length)) return a;
        let b = r.blocks.length - 1;
        while (b > 0 && r.blocks[b].stages.length === 0) b--;
        return { block: b, stage: Math.max(0, r.blocks[b].stages.length - 1) };
      });
    } catch (e) {
      setFailed(e instanceof Error ? e.message : String(e));
    } finally {
      setBusy(false);
    }
  };

  const blk = run && at ? run.blocks[at.block] : null;
  const cur = blk && at ? (blk.stages[at.stage] ?? null) : null;
  // What reached a block: the entries leaving the last stage of the blocks that forward to it.
  const arriving = (b: number): RunEntry[] | null => {
    if (!run || run.blocks[b].from.length === 0) return null;
    return run.blocks[b].from.flatMap((f) => {
      const st = run.blocks[f].stages;
      return st.length ? st[st.length - 1].entries : [];
    });
  };
  // The entries before this stage: the previous stage's, or what reached the block.
  const prev: (Shape & { source: number })[] = (() => {
    if (!run || !at || !blk) return [];
    if (at.stage > 0) return blk.stages[at.stage - 1].entries;
    return arriving(at.block) ?? lines.map((l, i) => ({ line: l, labels: parsedLabels ?? {}, metadata: {}, extracted: parsedLabels ?? {}, source: i }));
  })();
  const before = (e: RunEntry): Shape | undefined => {
    if (e.source < 0) return undefined;
    const p = prev.find((x) => x.source === e.source);
    // Labels and metadata carry over to the next block; its extracted map starts again from the labels.
    if (p && at?.stage === 0 && at.block > 0) return { ...p, extracted: p.labels };
    return p;
  };
  const sources = new Set(cur?.entries.map((e) => e.source) ?? []);
  const dropped = cur ? [...new Set(prev.map((p) => p.source))].filter((s) => s >= 0 && !sources.has(s)) : [];
  const changed = (e: RunEntry) => {
    const b = before(e);
    return !b || b.line !== e.line || JSON.stringify(b.labels) !== JSON.stringify(e.labels) || JSON.stringify(b.metadata) !== JSON.stringify(e.metadata) || JSON.stringify(b.extracted) !== JSON.stringify(e.extracted);
  };
  const shown = cur ? cur.entries.filter((e) => !onlyChanged || changed(e)) : [];
  /** A file:line that opens in the code panel when that file is in view. */
  const place = (file: string, line: number, short = false) => {
    const text = `${short ? file.split('/').pop() : file}:${line}`;
    return files.includes(file) ? (
      <button className="link" onClick={() => onReveal(file, line)}>
        {text}
      </button>
    ) : (
      <span className="mono" title="Open this file, or use Expand, to see it in the code panel">
        {text}
      </span>
    );
  };
  const atEnd = blk && at ? blk.stages.length === 0 || at.stage === blk.stages.length - 1 : false;

  const sentOn = () => {
    if (!run || !blk || !at) return null;
    const inRun = run.blocks.map((b, i) => (b.from.includes(at.block) ? i : -1)).filter((i) => i >= 0);
    const parts = [
      ...inRun.map((i) => (
        <button key={`b${i}`} className="link mono" onClick={() => setAt({ block: i, stage: 0 })}>
          {run.blocks[i].title}
        </button>
      )),
      ...blk.next.map((n) => (
        <span key={n} className="mono">
          {n}
        </span>
      )),
    ];
    if (parts.length === 0) return 'This block does not send its entries anywhere.';
    return (
      <>
        Sent on to{' '}
        {parts.map((p, i) => (
          <span key={i}>
            {i > 0 && ', '}
            {p}
          </span>
        ))}
        {blk.next.length > 0 && <span className="muted"> (only loki.process blocks are run)</span>}.
      </>
    );
  };

  return (
    <div className="rx run">
      <div className="rx-head">
        <div className="rx-title">
          <span className="mono">Run the sample</span>
          <span className="muted mono"> from {title}</span>
        </div>
        <button className="icon-btn" onClick={onClose} title="Close">
          ✕
        </button>
      </div>
      {node ? (
        <p className="rx-means">
          Alloy itself runs the sample through every stage of this block and follows forward_to into the next loki.process blocks, also through modules. You see each
          entry after every stage: its line, labels, structured metadata and extracted fields. Nothing is sent beyond the loki.process blocks.
        </p>
      ) : (
        <p className="rx-means rx-gone">This block is no longer in the file.</p>
      )}

      <label className="rx-label" htmlFor="run-labels">
        Labels of the sample
      </label>
      <input id="run-labels" className={`rx-input mono ${labelError ? 'rx-bad' : ''}`} value={labels} spellCheck={false} onChange={(e) => onLabels(e.target.value)} placeholder='job="sample", service="fw"' />
      {labelError ? <div className="rx-error">{labelError}</div> : <p className="rx-note">Stages like stage.match select on these, so give the labels your logs arrive with.</p>}

      <SampleEditor sample={sample} onSample={onSample} />
      <div className="rx-actions">
        <button className="btn btn-primary" disabled={!node || busy || lines.length === 0 || !!labelError} onClick={() => void go()} title="Run the sample through the blocks">
          {busy ? 'Running…' : run ? 'Run again' : 'Run'}
        </button>
        {run && !busy && (
          <span className="muted">
            {(run.tookMs / 1000).toFixed(1)} s{run.waited ? `, ${run.waited}` : ''}
          </span>
        )}
      </div>

      {failed && <div className="rx-error">{failed}</div>}
      {run?.error && (
        <div className="rx-error">
          Alloy did not run the blocks:{' '}
          {run.errorLine && run.errorBlock >= 0 ? place(run.blocks[run.errorBlock].file, run.errorLine) : null}{' '}
          <span className="mono">{run.error.replace(/^[^\s:]+:\d+:\d+:\s*/, '')}</span>
        </div>
      )}

      {run && !run.error && at && blk && (
        <>
          {run.blocks.length > 1 && (
            <div className="run-chain" role="tablist" aria-label="Blocks">
              {run.blocks.map((b, i) => (
                <span key={i} className="run-chain-item">
                  {i > 0 && <span className="run-arrow">→</span>}
                  <button
                    role="tab"
                    aria-selected={i === at.block}
                    className={`run-block ${i === at.block ? 'active' : ''}`}
                    onClick={() => setAt({ block: i, stage: Math.max(0, b.stages.length - 1) })}
                    title={`${b.title} in ${b.file}:${b.line}${b.from.length > 1 ? `, fed by ${b.from.map((f) => run.blocks[f].title).join(' and ')}` : ''}`}
                  >
                    <span className="mono">{b.title}</span>
                    <span className="run-file">{b.file.split('/').pop()}</span>
                  </button>
                </span>
              ))}
            </div>
          )}
          {blk.stages.length > 0 ? (
            <div className="run-stages" role="tablist" aria-label="Stages">
              {blk.stages.map((s, i) => (
                <button key={i} role="tab" aria-selected={i === at.stage} className={`run-stage ${i === at.stage ? 'active' : ''}`} onClick={() => setAt({ block: at.block, stage: i })} title={`After ${s.name} (${blk.file}:${s.line})`}>
                  <span className="run-stage-no">{i + 1}</span>
                  <span className="mono">{s.name.replace(/^stage\./, '')}</span>
                  <span className="run-count">{s.entries.length}</span>
                </button>
              ))}
            </div>
          ) : (
            <p className="rx-note">This block has no stages: it passes entries on unchanged.</p>
          )}
          {cur && (
            <>
              <div className="rx-summary">
                <span>
                  After <span className="mono">{cur.name}</span> ({place(blk.file, cur.line, true)}): <strong>{cur.entries.length}</strong> entr{cur.entries.length === 1 ? 'y' : 'ies'}
                  {dropped.length > 0 && <>, {dropped.length} {cur.name === 'stage.multiline' ? 'joined or dropped' : 'dropped'} here</>}
                </span>
                <span className="rx-spacer" />
                <label className="rx-only">
                  <input type="checkbox" checked={onlyChanged} onChange={(e) => setOnlyChanged(e.target.checked)} /> only changed by this stage
                </label>
              </div>
              <ol className="rx-results run-results">
                {shown.slice(0, 500).map((e, i) => {
                  const b = before(e);
                  return (
                    <li key={i} className={changed(e) ? 'rx-hit' : 'rx-miss'}>
                      <span className="rx-no mono" title="Line of the sample">
                        {e.source >= 0 ? e.source + 1 : '?'}
                      </span>
                      <div className="rx-line">
                        <div className={`mono rx-text ${b && b.line !== e.line ? 'run-line-new' : ''}`}>{e.line || <span className="muted">(empty line)</span>}</div>
                        <Chips kind="labels" now={e.labels} before={b?.labels} />
                        <Chips kind="metadata" now={e.metadata} before={b?.metadata} />
                        <Chips kind="extracted" now={e.extracted} before={b?.extracted} />
                      </div>
                    </li>
                  );
                })}
                {dropped.map((s) => {
                  // stage.multiline joins lines into the entry of the first line before them.
                  const into = cur.name === 'stage.multiline' ? Math.max(-1, ...cur.entries.map((e) => e.source).filter((x) => x < s)) : -1;
                  const text = prev.find((p) => p.source === s)?.line ?? lines[s];
                  return (
                    <li key={`d${s}`} className={into >= 0 ? 'run-joined' : 'run-dropped'}>
                      <span className="rx-no mono">{s + 1}</span>
                      <div className="rx-line">
                        <div className="mono rx-text">{text}</div>
                        <span className="run-drop-tag">{into >= 0 ? `joined to the entry of line ${into + 1}` : 'dropped by this stage'}</span>
                      </div>
                    </li>
                  );
                })}
              </ol>
              {shown.length > 500 && <p className="rx-note">Showing the first 500 of {shown.length} entries.</p>}
            </>
          )}
          {atEnd && <p className="rx-note run-next">{sentOn()}</p>}
        </>
      )}
      {run && (
        <details className="run-config">
          <summary>Config that Alloy ran</summary>
          <pre className="mono">{run.config}</pre>
        </details>
      )}
    </div>
  );
}
