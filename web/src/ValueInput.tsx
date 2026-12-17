// One value of the inspector: a string or boolean edited as such, anything
// else as an expression; commits on Enter or blur, reverts on Escape.
import { useEffect, useRef, useState } from 'react';
import { decodeString, encodeString } from './regex';
import { stdlibCall } from './stdlib';

type Mode = 'string' | 'bool' | 'raw';

// Catalog types written as an Alloy string; a leading * (optional) changes nothing.
const STRING_TYPES = new Set(['string', 'time.Duration', 'alloytypes.Secret', 'alloytypes.OptionalSecret', 'config.URL', 'regexp.Regexp', 'relabel.Regexp']);
const isStringType = (t?: string) => t !== undefined && STRING_TYPES.has(t.replace(/^\*/, ''));

function modeFor(type: string | undefined, text: string | undefined): Mode {
  if (type === 'bool' && (text === undefined || text === 'true' || text === 'false')) return 'bool';
  if (isStringType(type) && (text === undefined || decodeString(text) !== null)) return 'string';
  return 'raw';
}

/** An input that commits on Enter or blur and reverts on Escape. */
export function ValueInput({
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
  const shown = (m: Mode) => (text === undefined ? '' : m === 'string' ? (decodeString(text) ?? text) : text);
  const [value, setValue] = useState(shown(mode));
  const ref = useRef<HTMLInputElement | HTMLTextAreaElement>(null);
  useEffect(() => setValue(shown(mode)), [text]); // eslint-disable-line react-hooks/exhaustive-deps

  const commit = (v = value) => {
    // Leaving an empty new field sets nothing (an existing value can be emptied).
    if (text === undefined && v.trim() === '') return onCancel?.();
    // The app writes the quotes: "…", or `…` as the file had (and for new text with backslashes).
    // A function call typed into a text field is meant as one, not as text.
    const call = mode === 'string' && stdlibCall(v) !== undefined;
    if (call) setMode('raw');
    const expr = mode === 'string' && !call ? encodeString(v, text) : v.trim();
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
            setValue(value === '' && text === undefined ? '' : encodeString(value, text));
          }}
        >
          ƒ
        </button>
      )}
    </span>
  );
}
