// Mirrors the JSON of internal/web.

export type Phase = 'Pending' | 'Running' | 'Succeeded' | 'Failed';

export type ParamType = 'string' | 'number' | 'boolean' | 'choice';

export interface Param {
  name: string;
  type?: ParamType;
  description?: string;
  required?: boolean;
  default?: string;
  choices?: string[];
  pattern?: string;
}

export interface Me {
  user: string;
  demo: boolean;
}

export interface RunbookSummary {
  namespace: string;
  name: string;
  description: string;
  tags: string[];
  paramCount: number;
  lastRunName?: string;
  lastRunPhase?: Phase;
}

export interface RunSummary {
  namespace: string;
  name: string;
  runbook: string;
  phase: Phase;
  reason?: string;
  requestedBy?: string;
  createdAt: string;
  startTime?: string;
  completionTime?: string;
}

export interface RunbookDetail extends RunbookSummary {
  params: Param[];
  script?: string;
  command?: string[];
  image?: string;
  serviceAccountName?: string;
  timeoutSeconds: number;
  historyLimit: number;
  runs: RunSummary[];
}

export interface RunDetail extends RunSummary {
  params: Record<string, string>;
  message?: string;
  exitCode?: number;
  podName?: string;
}

export const finished = (p: Phase) => p === 'Succeeded' || p === 'Failed';
