// Component palette: drag a component onto the canvas (or into a declare).
import { useMemo, useState } from 'react';
import type { Catalog, Declare, Import } from './api';

export const DRAG_TYPE = 'application/x-alloy-component';

/** The component being dragged from the palette: drag events only tell the drop what it is. */
export const dragging: { component: string | null } = { component: null };

/** Groups that are open by default: the PoC is about logs. */
const OPEN = new Set(['loki', 'local']);

interface Item {
  name: string;
  note?: string;
}

function DraggableItem({ item, onAdd }: { item: Item; onAdd: (name: string) => void }) {
  return (
    <div
      className="pal-item mono"
      draggable
      onDragStart={(e) => {
        e.dataTransfer.setData(DRAG_TYPE, item.name);
        e.dataTransfer.effectAllowed = 'copy';
        dragging.component = item.name;
      }}
      onDragEnd={() => {
        dragging.component = null;
        window.dispatchEvent(new Event('palette-drag-end'));
      }}
      onDoubleClick={() => onAdd(item.name)}
      title={`Drag onto the canvas (or double-click to add): ${item.name}`}
    >
      <span>{item.name}</span>
      {item.note && <span className="pal-note">{item.note}</span>}
    </div>
  );
}

export function Palette({
  catalog,
  declares,
  imports,
  onAdd,
  disabled,
}: {
  catalog: Catalog;
  declares: Declare[];
  imports: Import[];
  onAdd: (name: string) => void;
  disabled: boolean;
}) {
  const [q, setQ] = useState('');
  const [open, setOpen] = useState<Set<string>>(OPEN);

  const groups = useMemo(() => {
    const out = new Map<string, Item[]>();
    for (const c of catalog.values()) {
      const g = c.name.split('.')[0];
      const note = c.community ? 'community' : c.stability === 'generally-available' ? undefined : c.stability.replace('public-preview', 'preview');
      out.set(g, [...(out.get(g) ?? []), { name: c.name, note }]);
    }
    return [...out.entries()].sort(([a], [b]) => (OPEN.has(b) ? 1 : 0) - (OPEN.has(a) ? 1 : 0) || a.localeCompare(b));
  }, [catalog]);

  const match = (n: string) => !q || n.toLowerCase().includes(q.toLowerCase());
  const custom: Item[] = declares.map((d) => ({ name: d.name, note: 'custom' })).filter((i) => match(i.name));
  // One section per import label (the same label may be imported in several files).
  const imported = new Map<string, { target: string; items: Item[] }>();
  for (const imp of imports) {
    if (!imp.target || imported.has(imp.label)) continue;
    const items = imp.declares.map((d) => ({ name: `${imp.label}.${d.name}`, note: 'imported' })).filter((i) => match(i.name));
    if (items.length > 0) imported.set(imp.label, { target: imp.target, items });
  }
  const language: Item[] = [
    { name: 'argument', note: 'in a declare' },
    { name: 'export', note: 'in a declare' },
    { name: 'declare', note: 'top level' },
  ].filter((i) => match(i.name));

  if (disabled) return <div className="muted small pal-disabled">Editing is off: the project is read-only or the code has errors.</div>;

  return (
    <div className="palette">
      <input className="pal-search" placeholder="Search components…" value={q} onChange={(e) => setQ(e.target.value)} />
      {custom.length > 0 && (
        <div className="pal-group">
          <div className="pal-head static">This module</div>
          {custom.map((i) => (
            <DraggableItem key={i.name} item={i} onAdd={onAdd} />
          ))}
        </div>
      )}
      {[...imported.entries()].map(([label, { target, items }]) => (
        <div key={`import:${label}`} className="pal-group">
          <div className="pal-head static" title={`import "${label}" loads ${target}`}>
            Imported as {label} <span className="muted small">{target}</span>
          </div>
          {items.map((i) => (
            <DraggableItem key={i.name} item={i} onAdd={onAdd} />
          ))}
        </div>
      ))}
      {language.length > 0 && (
        <div className="pal-group">
          <div className="pal-head static">Language</div>
          {language.map((i) => (
            <DraggableItem key={i.name} item={i} onAdd={onAdd} />
          ))}
        </div>
      )}
      {groups.map(([g, items]) => {
        const shown = items.filter((i) => match(i.name));
        if (shown.length === 0) return null;
        const isOpen = q !== '' || open.has(g);
        return (
          <div key={g} className="pal-group">
            <button
              className="pal-head"
              onClick={() => {
                const next = new Set(open);
                if (next.has(g)) next.delete(g);
                else next.add(g);
                setOpen(next);
              }}
            >
              <span className="caret">{isOpen ? '▾' : '▸'}</span>
              {g}
              <span className="muted small"> {shown.length}</span>
            </button>
            {isOpen && shown.map((i) => <DraggableItem key={i.name} item={i} onAdd={onAdd} />)}
          </div>
        );
      })}
    </div>
  );
}
