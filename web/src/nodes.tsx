import { createContext, useContext } from 'react';
import { Handle, Position, type NodeProps } from '@xyflow/react';
import { getSignalColor, getStageStyle, type PipelineGraphTheme } from '@grafana/alloy-pipeline-graph';
import { SIZE, type CanvasNode, type CanvasNodeData, type PortHandle } from './graph';

/** Red for errors, orange when the node only has warnings. */
function ProblemDot({ data }: { data: CanvasNodeData }) {
  const warn = data.problemLevel === 'warning';
  const n = data.problems;
  return <span className={`problem-dot${warn ? ' warn' : ''}`} title={`${n} ${warn ? (n === 1 ? 'warning' : 'warnings') : n === 1 ? 'problem' : 'problems'}`} />;
}

export const ThemeContext = createContext<PipelineGraphTheme | null>(null);
const useTheme = () => useContext(ThemeContext)!;

const STAGE_LABEL: Record<string, string> = { collect: 'Collect', process: 'Process', send: 'Send', other: '' };

function Ports({ handles, top }: { handles: PortHandle[]; top: number }) {
  const left = handles.filter((h) => h.side === 'left');
  const right = handles.filter((h) => h.side === 'right');
  const y = (i: number) => top + i * SIZE.rowHeight + SIZE.rowHeight / 2;
  return (
    <>
      {left.map((h, i) => (
        <div key={h.id} className="port port-left" style={{ top: y(i) }}>
          <Handle type="target" position={Position.Left} id={h.id} className={h.connected ? 'h-on' : 'h-off'} />
          <span>{h.label}</span>
        </div>
      ))}
      {right.map((h, i) => (
        <div key={h.id} className="port port-right" style={{ top: y(i) }}>
          <span>{h.label}</span>
          <Handle type="source" position={Position.Right} id={h.id} className={h.connected ? 'h-on' : 'h-off'} />
        </div>
      ))}
    </>
  );
}

function Badge({ origin }: { origin?: string }) {
  if (!origin || origin === 'builtin') return null;
  return <span className={`badge badge-${origin}`}>{origin}</span>;
}

export function ComponentNode({ data, selected }: NodeProps<CanvasNode>) {
  const theme = useTheme();
  const { node, stage, signals, handles, problems } = data;
  const stageColor = getStageStyle(stage).iconColor(theme);
  const signalColor = getSignalColor(signals[0], theme);
  return (
    <div
      className={`cnode ${selected ? 'selected' : ''} ${node.origin === 'unknown' ? 'unknown' : ''}`}
      style={{ ['--signal' as string]: signalColor, ['--stage' as string]: stageColor }}
    >
      <div className="cnode-head">
        <div className="cnode-type">
          {STAGE_LABEL[stage] && <span className="stage-dot" title={STAGE_LABEL[stage]} />}
          <span className="mono">{node.component}</span>
          <Badge origin={node.origin} />
        </div>
        <div className="cnode-label">{node.label}</div>
        {problems > 0 && <ProblemDot data={data} />}
      </div>
      <Ports handles={handles} top={SIZE.headerHeight} />
    </div>
  );
}

export function PortNode({ data, selected }: NodeProps<CanvasNode>) {
  const { node, handles } = data;
  return (
    <div className={`pnode pnode-${node.kind} ${selected ? 'selected' : ''}`}>
      <span className="pnode-kind">{node.kind}</span>
      <span className="pnode-label mono">{node.label}</span>
      {handles.map((h) => (
        <Handle
          key={h.id}
          type={h.side === 'left' ? 'target' : 'source'}
          position={h.side === 'left' ? Position.Left : Position.Right}
          id={h.id}
          className="h-on"
        />
      ))}
    </div>
  );
}

export function SmallNode({ data, selected }: NodeProps<CanvasNode>) {
  const { node, handles, problems } = data;
  return (
    <div className={`snode snode-${node.kind} ${selected ? 'selected' : ''}`}>
      <div className="mono snode-name">{node.component}</div>
      <div className="snode-label">{node.label || ' '}</div>
      {problems > 0 && <ProblemDot data={data} />}
      <Ports handles={handles} top={SIZE.smallHeight} />
    </div>
  );
}

export function DeclareNode({ data, selected }: NodeProps<CanvasNode>) {
  const { node, problems } = data;
  return (
    <div className={`dnode ${selected ? 'selected' : ''}`}>
      <div className="dnode-head">
        {node.component === 'declare' ? (
          <>
            <span className="dnode-kw">declare</span> <span className="mono">"{node.label}"</span>
          </>
        ) : (
          // A module instance opened up (expanded view).
          <span className="mono">
            {node.component} "{node.label}"
          </span>
        )}
        {problems > 0 && <ProblemDot data={data} />}
      </div>
    </div>
  );
}

export const nodeTypes = { component: ComponentNode, port: PortNode, small: SmallNode, declare: DeclareNode };
