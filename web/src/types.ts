// Mirrors the JSON of internal/web.

export type Phase = 'Pending' | 'AwaitingApproval' | 'Running' | 'Succeeded' | 'Failed';

export type Role = 'none' | 'viewer' | 'operator' | 'admin';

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
  role: Role;
  demo: boolean;
}

export interface RunbookSummary {
  namespace: string;
  name: string;
  description: string;
  folder?: string;
  tags: string[];
  paramCount: number;
  lastRunName?: string;
  lastRunPhase?: Phase;
  gitPath?: string;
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
  approval?: { required: boolean; approvers?: string[] };
  canEdit: boolean;
  git?: RunbookGit;
  notify: { channel: string; on: string[] }[];
  schedules: ScheduleSummary[];
  canRun: boolean;
}

export interface SyncProblem {
  path: string;
  object?: string;
  message: string;
}

export interface PullRequest {
  number: number;
  title: string;
  url: string;
  author?: string;
}

export interface ProjectGit {
  source: string;
  url: string;
  branch: string;
  path?: string;
  commit?: string;
  lastSyncTime?: string;
  suspended: boolean;
  message?: string;
  problems: SyncProblem[];
  pullRequests: PullRequest[];
  editable: boolean;
}

export interface Project {
  namespace: string;
  name: string;
  description?: string;
  runbooks: number;
  git?: ProjectGit;
  canSync: boolean;
  canCreate: boolean;
}

export interface RunbookGit {
  source: string;
  path: string;
  url: string;
  commit?: string;
}

export interface Source {
  yaml: string;
  git?: { repository: string; branch: string; path: string; sha?: string; url: string };
}

export interface SaveResult {
  pullRequest?: PullRequest;
  runbook?: { namespace: string; name: string };
}

export interface Decision {
  approved: boolean;
  by: string;
  at: string;
  comment?: string;
}

export interface Approval extends RunSummary {
  params: Record<string, string>;
  canApprove: boolean;
  why?: string;
}

export interface ScheduleSummary {
  namespace: string;
  name: string;
  runbook: string;
  cron: string;
  timeZone: string;
  params: Record<string, string>;
  suspended: boolean;
  concurrencyPolicy: string;
  lastScheduleTime?: string;
  nextScheduleTime?: string;
  lastRunName?: string;
  message?: string;
  canManage: boolean;
}

export interface RunDetail extends RunSummary {
  params: Record<string, string>;
  message?: string;
  exitCode?: number;
  podName?: string;
  approval?: Decision;
  cancel?: { by: string; at: string };
  requiresApproval: boolean;
  canApprove: boolean;
  canCancel: boolean;
  canRerun: boolean;
}

export const finished = (p: Phase) => p === 'Succeeded' || p === 'Failed';
