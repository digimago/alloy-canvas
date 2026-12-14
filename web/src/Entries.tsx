// Maps and lists edited as rows: one key and value (or one item) per row,
// with + and ×. The app writes the braces, brackets, commas and quotes; the
// server's formatter lays the result out as Alloy does.
import { useEffect, useState } from 'react';
import type { Attr } from './api';
import { ValueInput } from './ValueInput';

export interface RowsShape {
  shape: 'map' | 'list';
  /** Type of one value, for the value input; undefined: edited as an expression. */
  elem?: string;
  /** map[string]*string: an empty value means "use the key" (stage.labels and the like). */
  sameName: boolean;
}

// Item types a list row can hold; lists of receivers or targets are wired on the canvas.
const LIST_ITEMS = new Set(['string', 'alloytypes.Secret', 'time.Duration', 'bool', 'int', 'int32', 'int64', 'uint', 'float64']);

/** Whether a field of this catalog type is edited as rows, and how. */
export function rowsShape(type: string | undefined): RowsShape | null {
  if (!type) return null;
  const map = /^map\[string\](\*?)(.+)$/.exec(type);
  if (map) {
    const elem = map[2];
    const simple = !elem.startsWith('[]') && !elem.startsWith('map[') && !elem.startsWith('interface');
    return { shape: 'map', elem: simple ? elem : undefined, sameName: map[1] === '*' && elem === 'string' };
  }
  const list = /^\[\]\*?(.+)$/.exec(type);
  if (list && LIST_ITEMS.has(list[1])) return { shape: 'list', elem: list[1], sameName: false };
  return null;
}

/** Whether rows can show this value: unset, or a plain literal of the right shape. */
export function rowsFit(attr: Attr | undefined, rs: RowsShape): boolean {
  return attr === undefined || attr.shape === rs.shape;
}

interface Row {
  key: string;
  text: string;
}

const IDENT = /^[A-Za-z_][A-Za-z0-9_]*$/;

/** Alloy text for the rows: {key = value, ...} or [item, ...]. */
export function serialize(shape: 'map' | 'list', rows: Row[]): string {
  if (rows.length === 0) return shape === 'map' ? '{}' : '[]';
  if (shape === 'map') {
    const key = (k: string) => (IDENT.test(k) ? k : JSON.stringify(k));
    return `{\n${rows.map((r) => `\t${key(r.key)} = ${r.text},`).join('\n')}\n}`;
  }
  const one = `[${rows.map((r) => r.text).join(', ')}]`;
  return one.length <= 70 && !one.includes('\n') ? one : `[\n${rows.map((r) => `\t${r.text},`).join('\n')}\n]`;
}

/** A key input that commits on Enter or blur and reverts on Escape. */
function KeyInput({ value, disabled, autoFocus, onCommit, onCancel }: {
  value: string; disabled: boolean; autoFocus?: boolean; onCommit: (key: string) => void; onCancel?: () => void;
}) {
  const [v, setV] = useState(value);
  useEffect(() => setV(value), [value]);
  return (
    <input
      className="val-input mono entry-key"
      value={v}
      disabled={disabled}
      autoFocus={autoFocus}
      spellCheck={false}
      placeholder="key"
      aria-label="Key"
      onChange={(e) => setV(e.target.value)}
      onBlur={() => {
        const k = v.trim();
        if (k === value) return onCancel?.();
        if (k === '') {
          setV(value);
          return onCancel?.();
        }
        onCommit(k);
      }}
      onKeyDown={(e) => {
        if (e.key === 'Enter') {
          e.preventDefault();
          (e.target as HTMLElement).blur();
        } else if (e.key === 'Escape') {
          e.stopPropagation();
          setV(value);
          onCancel?.();
          requestAnimationFrame(() => (e.target as HTMLElement).blur());
        }
      }}
    />
  );
}

/**
 * The rows of a map or list. attr is undefined for a field that is not set
 * yet: the first committed row sets it.
 */
export function EntriesEditor({ attr, rs, editable, onSet, onRaw, autoAdd, onCancel }: {
  attr?: Attr;
  rs: RowsShape;
  editable: boolean;
  onSet: (text: string) => void;
  /** Switch to editing the whole value as one expression. */
  onRaw?: () => void;
  /** Start with an empty new row (a field that is being added). */
  autoAdd?: boolean;
  /** The new row of a field that is not set yet was left empty. */
  onCancel?: () => void;
}) {
  const rows: Row[] = (attr?.entries ?? []).map((e) => ({ key: e.key ?? '', text: e.text }));
  const [adding, setAdding] = useState(!!autoAdd);
  const [error, setError] = useState<string | null>(null);
  const isMap = rs.shape === 'map';
  const stopAdding = () => {
    setAdding(false);
    if (!attr) onCancel?.();
  };

  const write = (next: Row[]) => {
    const text = serialize(rs.shape, next);
    if (text !== attr?.text) onSet(text);
  };
  const setKey = (i: number, key: string) => {
    if (rows.some((r, j) => j !== i && r.key === key)) {
      setError(`"${key}" is already a key`);
      return;
    }
    setError(null);
    if (i === rows.length) {
      setAdding(false);
      write([...rows, { key, text: '""' }]);
    } else write(rows.map((r, j) => (j === i ? { ...r, key } : r)));
  };
  const setText = (i: number, text: string) => {
    setError(null);
    if (i === rows.length) {
      setAdding(false);
      write([...rows, { key: '', text }]);
    } else write(rows.map((r, j) => (j === i ? { ...r, text } : r)));
  };
  const remove = (i: number) => {
    setError(null);
    write(rows.filter((_, j) => j !== i));
  };

  const valueInput = (i: number, text: string | undefined, autoFocus = false) => (
    <ValueInput
      text={text}
      type={rs.elem}
      placeholder={rs.sameName ? 'the key' : isMap ? 'value' : 'item'}
      disabled={!editable}
      autoFocus={autoFocus}
      onCommit={(t) => setText(i, t)}
      onCancel={i === rows.length ? stopAdding : undefined}
    />
  );

  return (
    <div className={`entries entries-${rs.shape}`}>
      {rows.map((r, i) => (
        <div key={`${i}:${r.key}`} className="entry">
          {isMap && <KeyInput value={r.key} disabled={!editable} onCommit={(k) => setKey(i, k)} />}
          {isMap && <span className="entry-eq mono">=</span>}
          {valueInput(i, r.text)}
          {editable && (
            <button className="icon-btn small-btn" title={isMap ? `Remove ${r.key}` : 'Remove this item'} aria-label="Remove row" onClick={() => remove(i)}>
              ×
            </button>
          )}
        </div>
      ))}
      {adding && editable && (
        <div className="entry entry-new">
          {isMap && <KeyInput value="" disabled={false} autoFocus onCommit={(k) => setKey(rows.length, k)} onCancel={stopAdding} />}
          {isMap && <span className="entry-eq mono">=</span>}
          {isMap ? <span className="entry-hint muted">{rs.sameName ? 'type a key' : 'type a key, then its value'}</span> : valueInput(rows.length, undefined, true)}
          <button className="icon-btn small-btn" title="Cancel" aria-label="Cancel new row" onMouseDown={(e) => e.preventDefault()} onClick={stopAdding}>
            ×
          </button>
        </div>
      )}
      {rows.length === 0 && !adding && <span className="entry-empty muted mono">{isMap ? '{ }' : '[ ]'}</span>}
      {error && <div className="rx-error">{error}</div>}
      {editable && (
        <div className="entries-actions">
          {!adding && (
            <button className="tag-add" onClick={() => setAdding(true)}>
              + {isMap ? 'add key' : 'add item'}
            </button>
          )}
          {onRaw && (
            <button className="link entries-raw" onClick={onRaw} title="Edit the whole value as one Alloy expression">
              edit as expression
            </button>
          )}
        </div>
      )}
    </div>
  );
}
