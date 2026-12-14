// Inspector for the selected node: edit attributes, nested blocks and the label.
// Defaults are hidden unless "Show defaults" is on, and styled as unchanged
// in the list. Typing a value sets it; × removes it (back to the default).
import { useEffect, useRef, useState } from 'react';
import type { Attr, Block, BlockRef, Catalog, CatalogField, Model, ModelNode, Op } from './api';
import type { Editor } from './store';
import { docsUrl } from './types';
import { regexTarget, type RegexTarget } from './regex';

const DEFAULTS_KEY = 'alloy-canvas.showDefaults';

interface Props {
  node: ModelNode;
  model: Model;
  catalog: Catalog;
  editable: boolean;
  editor: Editor;
  onSelect: (id: string) => void;
  onShowCode: () => void;
  onOpenFile: (path: string) => void;
  onClose: () => void;
  onDelete: () => void;
  /** Open the regex tester on an expression field. */
  onTest: (target: RegexTarget) => void;
  /** Run a sample through this block (loki.process only). */
  onRun?: () => void;
}

/** What an edit in this inspector targets. */
interface Ctx {
  node: ModelNode;
  model: Model;
  editable: boolean;
  showDefaults: boolean;
  apply: (op: Omit<Op, 'node'>) => void;
  onSelect: (id: string) => void;
  onTest: (target: RegexTarget) => void;
}

/** Catalog fields for a block path like ["stage.match", "stage.regex"] within a component. */
function fieldsFor(top: CatalogField[] | null | undefined, path: string[]): CatalogField[] | undefined {
  let fields = top ?? undefined;
  for (const name of path) {
    if (!fields) return undefined;
    fields = fieldNamed(fields, name)?.fields;
  }
  return fields;
}

/** A block field by name; enum blocks: stage.regex is field "regex" of enum "stage". */
function fieldNamed(fields: CatalogField[], name: string): CatalogField | undefined {
  const f = fields.find((x) => x.kind === 'block' && x.name === name);
  if (f) return f;
  const dot = name.lastIndexOf('.');
  const en = fields.find((x) => x.kind === 'enum' && x.name === name.slice(0, dot));
  return en?.fields?.find((x) => x.name === name.slice(dot + 1));
}

// ---------- value editing ----------

type Mode = 'string' | 'bool' | 'raw';

const isStringType = (t?: string) => t === 'string' || t === 'time.Duration' || t === 'alloytypes.Secret' || t === 'alloytypes.OptionalSecret';

function unquote(text: string): string | null {
  if (!/^"[\s\S]*"$/.test(text)) return null;
  try {
    return JSON.parse(text) as string;
  } catch {
    return null;
  }
}

function modeFor(type: string | undefined, text: string | undefined): Mode {
  if (type === 'bool' && (text === undefined || text === 'true' || text === 'false')) return 'bool';
  if (isStringType(type) && (text === undefined || unquote(text) !== null)) return 'string';
  return 'raw';
}

/** An input that commits on Enter or blur and reverts on Escape. */
function ValueInput({
  text,
  type,
  placeholder,
  disabled,
  autoFocus,
  onCommit,
  onCancel,
}: {
  text?: string;
  type?: string;
  placeholder?: string;
  disabled: boolean;
  autoFocus?: boolean;
  onCommit: (expr: string) => void;
  onCancel?: () => void;
}) {
  const [mode, setMode] = useState<Mode>(() => modeFor(type, text));
  const shown = (m: Mode) => (text === undefined ? '' : m === 'string' ? (unquote(text) ?? text) : text);
  const [value, setValue] = useState(shown(mode));
  const ref = useRef<HTMLInputElement | HTMLTextAreaElement>(null);
  useEffect(() => setValue(shown(mode)), [text]); // eslint-disable-line react-hooks/exhaustive-deps

  const commit = (v = value) => {
    // Leaving an empty new field sets nothing (an existing value can be emptied).
    if (text === undefined && v.trim() === '') return onCancel?.();
    const expr = mode === 'string' ? JSON.stringify(v) : v.trim();
    if (expr === '' && mode !== 'string') return onCancel?.();
    if (expr !== text) onCommit(expr);
    else onCancel?.();
  };

  if (mode === 'bool') {
    return (
      <select className="val-input mono" disabled={disabled} value={value} autoFocus={autoFocus} onChange={(e) => commit(e.target.value)}>
        {text === undefined && <option value="">{placeholder ?? 'choose…'}</option>}
        <option value="true">true</option>
        <option value="false">false</option>
      </select>
    );
  }
  const multiline = mode === 'raw' && value.includes('\n');
  const common = {
    className: `val-input mono ${mode === 'raw' ? 'is-raw' : ''}`,
    value,
    placeholder,
    disabled,
    autoFocus,
    spellCheck: false,
    onChange: (e: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) => setValue(e.target.value),
    onBlur: () => commit(),
    onKeyDown: (e: React.KeyboardEvent) => {
      if (e.key === 'Enter' && (!multiline || e.metaKey || e.ctrlKey)) {
        e.preventDefault();
        (e.target as HTMLElement).blur();
      } else if (e.key === 'Escape') {
        e.stopPropagation();
        setValue(shown(mode));
        onCancel?.();
        requestAnimationFrame(() => (ref.current as HTMLElement | null)?.blur());
      }
    },
  };
  return (
    <span className="val-wrap">
      {multiline ? (
        <textarea ref={ref as React.RefObject<HTMLTextAreaElement>} rows={Math.min(8, value.split('\n').length)} {...common} />
      ) : (
        <input ref={ref as React.RefObject<HTMLInputElement>} {...common} />
      )}
      {mode === 'string' && (
        <button
          className="mode-btn"
          tabIndex={-1}
          title="Edit as an expression (for example env(&quot;X&quot;) or a reference)"
          disabled={disabled}
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            setMode('raw');
            setValue(value === '' && text === undefined ? '' : JSON.stringify(value));
          }}
        >
          ƒ
        </button>
      )}
    </span>
  );
}

// ---------- rows ----------

function AttrRow({ attr, field, prefix, path, block, siblings, ctx }: {
  attr: Attr; field?: CatalogField; prefix: string; path: BlockRef[]; block: string; siblings: Attr[]; ctx: Ctx;
}) {
  const [rawRefs, setRawRefs] = useState(false);
  const test = regexTarget(ctx.node, block, path, attr, siblings);
  const set = (value: string) => ctx.apply({ op: 'setAttr', path, name: attr.name, value });
  const unset = () => ctx.apply({ op: 'unsetAttr', path, name: attr.name });
  const isDefault = field?.optional && field.default !== undefined && field.default === attr.text;
  const remove = ctx.editable && (
    <button className="icon-btn small-btn" title={field && !field.optional ? 'Remove (this field is required)' : 'Remove: use the default'} onClick={unset}>
      ×
    </button>
  );

  if (attr.kind === 'refs' && !rawRefs) {
    const edges = ctx.model.edges.filter((e) => e.holder === ctx.node.id && e.attr === prefix + attr.name);
    return (
      <div className="attr">
        <span className="attr-name mono" title={field?.type}>
          {attr.name}
        </span>
        <span className="attr-refs">
          {edges.map((e) => (
            <span key={e.id} className="ref-chip mono">
              <button className="ref-go" onClick={() => ctx.onSelect(e.exporter)} title="Select">
                {attr.refs?.[e.index] ?? e.export}
              </button>
              {ctx.editable && !e.expr && (
                <button className="ref-x" title="Disconnect" onClick={() => ctx.apply({ op: 'disconnect', path, name: attr.name, index: e.index })}>
                  ×
                </button>
              )}
            </span>
          ))}
          {ctx.editable && (
            <button className="icon-btn small-btn" title="Edit as an expression" onClick={() => setRawRefs(true)}>
              ✎
            </button>
          )}
        </span>
        {remove}
      </div>
    );
  }
  return (
    <div className="attr">
      <span className="attr-name mono" title={field?.type}>
        {attr.name}
      </span>
      <span className="attr-edit">
        <ValueInput text={attr.text} type={field?.type} disabled={!ctx.editable} autoFocus={rawRefs} onCommit={set} onCancel={() => setRawRefs(false)} />
        {test && (
          <button className="test-btn" onClick={() => ctx.onTest(test)} title="Try this expression on sample log lines">
            Test
          </button>
        )}
        {isDefault && ctx.editable && (
          <button className="hint-default" onClick={unset} title="The value is the same as Alloy's default">
            equals default – remove?
          </button>
        )}
      </span>
      {remove}
    </div>
  );
}

/** Fields not in the file: required ones (red) always, optional ones (muted) with "Show defaults". */
function UnsetRows({ fields, setNames, path, ctx }: { fields?: CatalogField[]; setNames: Set<string>; path: BlockRef[]; ctx: Ctx }) {
  const [editing, setEditing] = useState<string | null>(null);
  if (!fields) return null;
  const unset = (f: CatalogField) => (f.kind === 'attr' || f.kind === 'block') && !setNames.has(f.name);
  const missing = fields.filter((f) => unset(f) && !f.optional);
  const defaults = ctx.showDefaults ? fields.filter((f) => unset(f) && f.optional) : [];
  const row = (f: CatalogField, required: boolean) => {
    if (f.kind === 'block') {
      return (
        <div key={f.name} className={`attr ${required ? 'attr-missing' : 'attr-default'}`} title={required ? 'Required block' : 'Optional block, not in the file'}>
          <span className="attr-name mono">{f.name}</span>
          <span className="attr-value mono">{required ? 'required block' : '{ … }'}</span>
          {ctx.editable ? (
            <button className="tag-add" onClick={() => ctx.apply({ op: 'addNestedBlock', path, name: f.name, index: -1 })}>
              + add
            </button>
          ) : (
            !required && <span className="tag-default">default</span>
          )}
        </div>
      );
    }
    const isEditing = editing === f.name;
    return (
      <div key={f.name} className={`attr ${required ? 'attr-missing' : 'attr-default'} ${isEditing ? 'editing' : ''}`} title={`${required ? 'Required, not set' : 'Not in the file: Alloy uses the default'}. Type: ${f.type}`}>
        <span className="attr-name mono">{f.name}</span>
        {isEditing ? (
          <span className="attr-edit">
            <ValueInput
              type={f.type}
              placeholder={f.default ?? f.type}
              disabled={false}
              autoFocus
              onCommit={(value) => {
                setEditing(null);
                ctx.apply({ op: 'setAttr', path, name: f.name, value });
              }}
              onCancel={() => setEditing(null)}
            />
          </span>
        ) : (
          <button className="attr-value mono as-text" disabled={!ctx.editable} onClick={() => setEditing(f.name)} title={ctx.editable ? 'Click to set a value' : undefined}>
            {required ? 'required, not set' : (f.default ?? '—')}
          </button>
        )}
        {!required && !isEditing && <span className="tag-default">default</span>}
      </div>
    );
  };
  return (
    <>
      {missing.map((f) => row(f, true))}
      {defaults.map((f) => row(f, false))}
    </>
  );
}

/** "+ block" menu: optional blocks, repeatable blocks and enum variants (stage.*). */
function AddBlockMenu({ fields, setNames, path, ctx }: { fields?: CatalogField[]; setNames: Set<string>; path: BlockRef[]; ctx: Ctx }) {
  if (!fields || !ctx.editable) return null;
  const names: string[] = [];
  for (const f of fields) {
    if (f.kind === 'block' && (f.repeated || !setNames.has(f.name))) names.push(f.name);
    if (f.kind === 'enum') for (const v of f.fields ?? []) names.push(`${f.name}.${v.name}`);
  }
  if (names.length === 0) return null;
  return (
    <select
      className="add-block mono"
      value=""
      onChange={(e) => e.target.value && ctx.apply({ op: 'addNestedBlock', path, name: e.target.value, index: -1 })}
      title="Add a nested block at the end"
    >
      <option value="">+ block…</option>
      {names.map((n) => (
        <option key={n} value={n}>
          {n}
        </option>
      ))}
    </select>
  );
}

function BlockView({ block, pos, count, prefix, path, names, catalogTop, ctx }: {
  block: Block; pos: number; count: number; prefix: string; path: BlockRef[]; names: string[]; catalogTop?: CatalogField[] | null; ctx: Ctx;
}) {
  const [open, setOpen] = useState(true);
  const myNames = [...names, block.name];
  const myPath = [...path, { name: block.name, index: block.index }];
  const attrPrefix = `${prefix}${block.name}[${block.index}].`;
  const fields = fieldsFor(catalogTop, myNames);
  const setNames = new Set([...block.attrs.map((a) => a.name), ...block.blocks.map((b) => b.name)]);
  return (
    <div className="block">
      <div className="block-head">
        <button className="block-toggle" onClick={() => setOpen(!open)}>
          <span className="caret">{open ? '▾' : '▸'}</span>
          <span className="mono">{block.name}</span>
          {block.label && <span className="mono muted"> "{block.label}"</span>}
        </button>
        {ctx.editable && (
          <span className="block-actions">
            <button className="icon-btn small-btn" disabled={pos === 0} title="Move up" onClick={() => ctx.apply({ op: 'moveNestedBlock', path: myPath, to: pos - 1 })}>
              ↑
            </button>
            <button className="icon-btn small-btn" disabled={pos === count - 1} title="Move down" onClick={() => ctx.apply({ op: 'moveNestedBlock', path: myPath, to: pos + 1 })}>
              ↓
            </button>
            <button className="icon-btn small-btn" title="Remove this block" onClick={() => ctx.apply({ op: 'removeNestedBlock', path: myPath })}>
              ×
            </button>
          </span>
        )}
      </div>
      {open && (
        <div className="block-body">
          {block.comment && <div className="comment mono">{block.comment}</div>}
          {block.attrs.map((a) => (
            <AttrRow key={a.name} attr={a} field={fields?.find((f) => f.name === a.name)} prefix={attrPrefix} path={myPath} block={block.name} siblings={block.attrs} ctx={ctx} />
          ))}
          {block.blocks.map((b, i) => (
            <BlockView key={`${b.name}[${b.index}]`} block={b} pos={i} count={block.blocks.length} prefix={attrPrefix} path={myPath} names={myNames} catalogTop={catalogTop} ctx={ctx} />
          ))}
          <UnsetRows fields={fields} setNames={setNames} path={myPath} ctx={ctx} />
          <AddBlockMenu fields={fields} setNames={setNames} path={myPath} ctx={ctx} />
        </div>
      )}
    </div>
  );
}

function LabelEditor({ node, editable, onRename }: { node: ModelNode; editable: boolean; onRename: (label: string) => void }) {
  const [value, setValue] = useState(node.label);
  const can = editable && !!node.label && (node.kind === 'component' || node.kind === 'argument');
  if (!can) return <div className="insp-label">{node.label ? `"${node.label}"` : node.component}</div>;
  const valid = /^[A-Za-z_][A-Za-z0-9_]*$/.test(value);
  return (
    <input
      className={`insp-label label-input mono ${valid ? '' : 'invalid'}`}
      value={value}
      spellCheck={false}
      title="Rename: references to it are updated too"
      onChange={(e) => setValue(e.target.value)}
      onBlur={() => {
        if (value !== node.label && valid) onRename(value);
        else setValue(node.label);
      }}
      onKeyDown={(e) => {
        if (e.key === 'Enter') (e.target as HTMLInputElement).blur();
        if (e.key === 'Escape') {
          e.stopPropagation();
          setValue(node.label);
        }
      }}
    />
  );
}

export function Inspector({ node, model, catalog, editable, editor, onSelect, onShowCode, onOpenFile, onClose, onDelete, onTest, onRun }: Props) {
  const [showDefaults, setShowDefaults] = useState(() => localStorage.getItem(DEFAULTS_KEY) === '1');
  const toggle = () => {
    localStorage.setItem(DEFAULTS_KEY, showDefaults ? '0' : '1');
    setShowDefaults(!showDefaults);
  };
  const comp = node.kind === 'component' ? catalog.get(node.component) : undefined;
  const problems = model.problems.filter((p) => p.node === node.id);
  const setNames = new Set([...node.attrs.map((a) => a.name), ...node.blocks.map((b) => b.name)]);
  const incoming = model.edges.filter((e) => e.exporter === node.id);
  const ctx: Ctx = {
    node,
    model,
    editable,
    showDefaults,
    onSelect,
    onTest,
    apply: (op) => void editor.apply([{ ...op, node: node.id } as Op]),
  };

  const rename = async (label: string) => {
    const newId = node.id.slice(0, node.id.length - node.label.length) + label;
    const m = await editor.apply([{ op: 'renameBlock', node: node.id, label }]);
    if (m?.nodes.some((n) => n.id === newId)) {
      editor.movePosition(node.id, newId, node.file);
      onSelect(newId);
    }
  };

  const docs = docsUrl(node, model.alloy);

  return (
    <aside className="inspector">
      <div className="insp-head">
        <div className="insp-title">
          <div className="mono insp-type">
            {node.component}
            {node.origin && node.origin !== 'builtin' && <span className={`badge badge-${node.origin}`}>{node.origin}</span>}
          </div>
          <LabelEditor key={node.label} node={node} editable={editable} onRename={(l) => void rename(l)} />
        </div>
        {docs && (
          <a className="icon-btn help-btn" href={docs} target="_blank" rel="noopener noreferrer" title={`${node.component} in the Alloy documentation (grafana.com)`} aria-label={`Documentation for ${node.component}`}>
            ?
          </a>
        )}
        {editable && node.kind !== 'config' && (
          <button className="icon-btn danger" onClick={onDelete} title="Delete (⌫)">
            🗑
          </button>
        )}
        <button className="icon-btn" onClick={onClose} title="Close (Esc)">
          ✕
        </button>
      </div>
      <div className="insp-meta">
        <button className="link" onClick={onShowCode}>
          {node.file}:{node.range.line}
        </button>
        {comp && <span className="muted">{comp.community ? 'community' : comp.stability}</span>}
      </div>
      {onRun && (
        <button className="btn run-btn" onClick={onRun} title="Run sample log lines through this block's stages with Alloy">
          ▶ Run sample
        </button>
      )}
      {node.defined && node.defined !== node.file && (
        <div className="insp-link">
          Defined in{' '}
          <button className="link mono" onClick={() => onOpenFile(node.defined!)} title="Open the module file">
            {node.defined}
          </button>
        </div>
      )}
      {node.kind === 'import' && (
        <div className="insp-link">
          {node.target ? (
            <>
              Loads{' '}
              <button className="link mono" onClick={() => onOpenFile(node.target!)} title="Open the imported module">
                {node.target}
              </button>
              {node.note && <div className="muted small">{node.note}</div>}
            </>
          ) : (
            <span className="muted">{node.note ?? 'The imported module is not found in this project.'}</span>
          )}
        </div>
      )}
      {node.comment && <div className="comment mono">{node.comment}</div>}
      {problems.map((p, i) => (
        <div key={i} className={`insp-problem ${p.severity}`}>
          {p.message}
        </div>
      ))}

      {node.kind !== 'declare' && (
        <>
          <div className="insp-section">
            <span>Arguments</span>
            {comp && (
              <label className="toggle" title="Show the attributes that are not set and use Alloy's default">
                <input type="checkbox" checked={showDefaults} onChange={toggle} />
                <span>Show defaults</span>
              </label>
            )}
          </div>
          {node.attrs.length === 0 && node.blocks.length === 0 && !showDefaults && !comp && !node.arguments?.length && <div className="muted small">Nothing set.</div>}
          {node.attrs.map((a) => (
            <AttrRow key={a.name} attr={a} field={comp?.args?.find((f) => f.name === a.name)} prefix="" path={[]} block={node.component} siblings={node.attrs} ctx={ctx} />
          ))}
          {node.blocks.map((b, i) => (
            <BlockView key={`${b.name}[${b.index}]`} block={b} pos={i} count={node.blocks.length} prefix="" path={[]} names={[]} catalogTop={comp?.args} ctx={ctx} />
          ))}
          {comp && <UnsetRows fields={comp.args ?? undefined} setNames={setNames} path={[]} ctx={ctx} />}
          {comp && <AddBlockMenu fields={comp.args ?? undefined} setNames={setNames} path={[]} ctx={ctx} />}
          {!comp && node.arguments && node.arguments.some((a) => !setNames.has(a)) && (
            <div className="muted small unset-args">
              Not set: <span className="mono">{node.arguments.filter((a) => !setNames.has(a)).join(', ')}</span>
            </div>
          )}
          {!comp && editable && node.kind === 'component' && <NewAttr ctx={ctx} />}
        </>
      )}

      {node.exports.length > 0 && (
        <>
          <div className="insp-section">
            <span>Exports</span>
          </div>
          {node.exports.map((x) => {
            const users = incoming.filter((e) => e.export === x);
            const type = comp?.exports?.find((f) => f.name === x)?.type;
            return (
              <div key={x} className="attr">
                <span className="attr-name mono">{x}</span>
                <span className="attr-refs">
                  {type && <span className="muted mono small">{type}</span>}
                  {users.map((e) => (
                    <button key={e.id} className="ref-chip mono" onClick={() => onSelect(e.holder)}>
                      ← {model.nodes.find((n) => n.id === e.holder)?.ref ?? e.holder.split('/').pop()}.{e.attr}
                    </button>
                  ))}
                </span>
              </div>
            );
          })}
        </>
      )}
    </aside>
  );
}

/** For components without a catalog entry (custom, imported): set any argument by name. */
function NewAttr({ ctx }: { ctx: Ctx }) {
  const [name, setName] = useState('');
  return (
    <div className="attr attr-new">
      <input className="val-input mono attr-name-input" placeholder="argument" value={name} onChange={(e) => setName(e.target.value)} spellCheck={false} />
      <span className="attr-edit">
        <ValueInput
          key={name}
          disabled={!/^[A-Za-z_]\w*$/.test(name)}
          placeholder="value (expression)"
          onCommit={(value) => {
            ctx.apply({ op: 'setAttr', path: [], name, value });
            setName('');
          }}
        />
      </span>
    </div>
  );
}
