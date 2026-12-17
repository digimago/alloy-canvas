// Relabel rule actions as the server describes them (/api/relabel): what each
// does and which fields it uses. Loaded once at start.
import { fetchRelabel, type RelabelAction } from './api';

let actions: RelabelAction[] = [];

export async function loadRelabel(): Promise<void> {
  actions = await fetchRelabel();
}

export const relabelActions = () => actions;
export const relabelAction = (name: string) => actions.find((a) => a.name === name);

/** A block field holds relabel rules: rule, write_relabel_config, relabel_rule, … */
export const isRelabelRule = (type: string | undefined) => !!type && /relabel\.Config$/.test(type);
