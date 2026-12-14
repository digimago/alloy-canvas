// Deploy: review the changes against the last commit, check them with Alloy,
// then commit and push to the configured branch.
import { useEffect, useMemo, useRef, useState } from 'react';
import { EditorState } from '@codemirror/state';
import { EditorView, lineNumbers } from '@codemirror/view';
import { MergeView } from '@codemirror/merge';
import { alloyHighlight, alloyLanguage } from './alloyLang';
import { deploy, validate, type DeployFailure, type DeployResult, type FileChange, type GitStatus, type Problem, type Validation } from './api';

interface Props {
  git: GitStatus;
  onClose: () => void;
  onValidated: (v: Validation) => void;
  onDeployed: () => void;
  onReveal: (p: Problem) => void;
}

const STEP_LABEL: Record<string, string> = { syntax: 'Syntax and formatting', validate: 'alloy validate (root configs)', check: 'Check run (modules loaded by Alloy)' };

function Diff({ change }: { change: FileChange }) {
  const host = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const ext = [lineNumbers(), alloyLanguage, alloyHighlight, EditorState.readOnly.of(true), EditorView.editable.of(false)];
    const view = new MergeView({
      a: { doc: change.before, extensions: ext },
      b: { doc: change.after, extensions: ext },
      parent: host.current!,
      collapseUnchanged: { margin: 3, minSize: 6 },
      gutter: true,
    });
    return () => view.destroy();
  }, [change]);
  return (
    <div className="diff">
      <div className="diff-heads">
        <span>Last commit</span>
        <span>Now</span>
      </div>
      <div className="diff-body" ref={host} />
    </div>
  );
}

function suggestMessage(changes: FileChange[]): string {
  const names = changes.filter((c) => c.deployable).map((c) => c.path.split('/').pop()!.replace(/\.alloy$/, ''));
  if (names.length === 0) return '';
  return `Update ${names.slice(0, 3).join(', ')}${names.length > 3 ? ` and ${names.length - 3} more` : ''}`;
}

export function DeployDialog({ git, onClose, onValidated, onDeployed, onReveal }: Props) {
  const deployable = useMemo(() => git.changes.filter((c) => c.deployable), [git]);
  const [selected, setSelected] = useState<string | null>(deployable[0]?.path ?? git.changes[0]?.path ?? null);
  const [validation, setValidation] = useState<Validation | null>(null);
  const [validating, setValidating] = useState(false);
  const [validateError, setValidateError] = useState<string | null>(null);
  const [message, setMessage] = useState(() => suggestMessage(git.changes));
  const [busy, setBusy] = useState(false);
  const [result, setResult] = useState<DeployResult | null>(null);
  const [failure, setFailure] = useState<DeployFailure | null>(null);

  const runValidate = async () => {
    setValidating(true);
    setValidateError(null);
    try {
      const v = await validate();
      setValidation(v);
      onValidated(v);
    } catch (e) {
      setValidateError((e as Error).message);
    } finally {
      setValidating(false);
    }
  };
  useEffect(() => {
    void runValidate();
  }, []); // eslint-disable-line react-hooks/exhaustive-deps

  useEffect(() => {
    const f = (e: KeyboardEvent) => e.key === 'Escape' && !busy && onClose();
    window.addEventListener('keydown', f);
    return () => window.removeEventListener('keydown', f);
  }, [onClose, busy]);

  const change = git.changes.find((c) => c.path === selected);
  const pending = git.ahead > 0 ? git.ahead : 0;
  const nothing = deployable.length === 0 && pending === 0;
  const blocked = git.problem ?? (nothing ? 'Nothing to deploy: no changes since the last commit.' : null);
  const canDeploy = !blocked && !busy && !validating && !!validation?.ok && message.trim() !== '' && !result;

  const run = async () => {
    setBusy(true);
    setFailure(null);
    const r = await deploy(message.trim()).catch((e) => ({ ok: false as const, failure: { error: (e as Error).message } as DeployFailure }));
    setBusy(false);
    if (r.ok) {
      setResult(r.result);
    } else {
      setFailure(r.failure);
      if (r.failure.validation) {
        setValidation(r.failure.validation);
        onValidated(r.failure.validation);
      }
    }
    onDeployed();
  };

  return (
    <div className="modal-back" onClick={() => !busy && onClose()}>
      <div className="modal deploy" role="dialog" aria-modal="true" aria-label="Deploy" onClick={(e) => e.stopPropagation()}>
        <div className="deploy-head">
          <div>
            <div className="modal-title">Deploy</div>
            {git.repo && (
              <div className="muted small">
                Commit to <b className="mono">{git.target}</b> and push to <span className="mono">{git.remote}</span>
                {git.remoteUrl && <span className="mono"> ({git.remoteUrl})</span>}
                {git.head && (
                  <>
                    {' '}
                    · last commit <span className="mono">{git.head.short}</span> {git.head.subject}
                  </>
                )}
              </div>
            )}
          </div>
          <button className="icon-btn" onClick={onClose} disabled={busy} title="Close (Esc)">
            ✕
          </button>
        </div>

        {git.problem && <div className="deploy-blocked">{git.problem}</div>}

        <div className="deploy-main">
          <div className="deploy-files">
            <div className="deploy-section">Changes</div>
            {git.changes.length === 0 && <div className="muted small">No changes since the last commit.</div>}
            {pending > 0 && (
              <div className="muted small">
                {pending} commit{pending > 1 ? 's' : ''} not pushed yet.
              </div>
            )}
            {git.changes.map((c) => (
              <button
                key={c.path}
                className={`deploy-file ${c.path === selected ? 'active' : ''} ${c.deployable ? '' : 'excluded'}`}
                onClick={() => setSelected(c.path)}
                title={c.deployable ? c.path : `${c.path} – not deployed (only .alloy files and alloy-canvas.json are)`}
              >
                <span className={`chg chg-${c.status}`}>{c.status === 'added' ? 'A' : c.status === 'deleted' ? 'D' : 'M'}</span>
                <span className="mono">{c.path}</span>
              </button>
            ))}
          </div>
          <div className="deploy-diff">
            {change && change.deployable ? (
              <Diff key={change.path} change={change} />
            ) : change ? (
              <div className="muted pad">This file is not part of the deploy.</div>
            ) : (
              <div className="muted pad">Nothing to compare.</div>
            )}
          </div>
        </div>

        <div className="deploy-check">
          <div className="deploy-section">
            Check
            <button className="link small" onClick={() => void runValidate()} disabled={validating || busy}>
              {validating ? 'checking…' : 'run again'}
            </button>
          </div>
          {validateError && <div className="insp-problem error">{validateError}</div>}
          <div className="steps">
            {(validation?.steps ?? []).map((s) => (
              <div key={s.name} className={`step step-${validating ? 'running' : s.status}`} title={s.detail}>
                <span className="step-icon">{validating ? '…' : s.status === 'ok' ? '✓' : s.status === 'failed' ? '✕' : '–'}</span>
                {STEP_LABEL[s.name] ?? s.name}
                <span className="muted small">
                  {s.detail}
                  {s.seconds && ` · ${s.seconds}s`}
                </span>
              </div>
            ))}
            {!validation && validating && <div className="step step-running">Checking with Alloy…</div>}
          </div>
          {validation && validation.problems.length > 0 && (
            <div className="deploy-problems">
              {validation.problems.map((p, i) => (
                <button key={i} className={`problem-row ${p.severity}`} onClick={() => onReveal(p)}>
                  {p.file && (
                    <span className="mono">
                      {p.file}
                      {p.range.line ? `:${p.range.line}` : ''}
                    </span>
                  )}{' '}
                  {p.message}
                </button>
              ))}
            </div>
          )}
        </div>

        {result ? (
          <div className="deploy-done">
            <span className="step-icon ok">✓</span>
            <div>
              {result.commit ? (
                <>
                  Pushed <span className="mono">{result.commit.short}</span> “{result.commit.subject}” to{' '}
                </>
              ) : (
                'Pushed to '
              )}
              <span className="mono">
                {result.remote}/{result.branch}
              </span>
              . Collectors that pull this branch pick it up at their next poll.
            </div>
            {result.collectorUrl && (
              <a className="btn" href={result.collectorUrl} target="_blank" rel="noreferrer noopener">
                Open the collector UI ↗
              </a>
            )}
            <button className="btn btn-primary" onClick={onClose}>
              Done
            </button>
          </div>
        ) : (
          <div className="deploy-foot">
            {failure && (
              <div className="insp-problem error deploy-failure">
                {failure.error}
                {failure.committed && (
                  <>
                    {' '}
                    (Committed <span className="mono">{failure.committed.short}</span> locally.)
                  </>
                )}
              </div>
            )}
            <input
              className="deploy-msg"
              placeholder="Commit message"
              value={message}
              onChange={(e) => setMessage(e.target.value)}
              onKeyDown={(e) => e.key === 'Enter' && canDeploy && void run()}
              disabled={!!blocked || busy}
              aria-label="Commit message"
            />
            <button className="btn btn-primary" disabled={!canDeploy} onClick={() => void run()} title={blocked ?? (validation && !validation.ok ? 'Fix the errors first' : undefined)}>
              {busy ? 'Deploying…' : deployable.length > 0 ? 'Commit and push' : 'Push'}
            </button>
          </div>
        )}
      </div>
    </div>
  );
}
