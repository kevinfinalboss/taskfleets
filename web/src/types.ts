// Mirrors the JSON of internal/web.

export type Phase = 'Pending' | 'AwaitingApproval' | 'Running' | 'Succeeded' | 'Failed';

export type Role = 'none' | 'viewer' | 'operator' | 'admin';

export type ParamType = 'string' | 'number' | 'boolean' | 'choice' | 'secret';

export interface Param {
  name: string;
  type?: ParamType;
  description?: string;
  required?: boolean;
  default?: string;
  choices?: string[];
  /** The choices are listed from the cluster when the form opens. */
  choicesFrom?: { kubernetes: { apiVersion?: string; resource: string; namespace?: string; labelSelector?: string } };
  pattern?: string;
}

export interface Choices {
  choices: string[];
  /** The param to fill in first, when the choices depend on it. */
  waiting?: string;
}

export interface Concurrency {
  policy: 'Allow' | 'Forbid' | 'Queue';
  keyParams?: string[];
}

export interface AuditEntry {
  time: string;
  user?: string;
  action: string;
  target?: string;
  outcome: 'ok' | 'denied' | string;
  details?: Record<string, string>;
}

export interface Me {
  user: string;
  role: Role;
  demo: boolean;
  /** Whether the user can make personal API tokens. */
  tokens: boolean;
  /** Whether the user can read some of the audit log. */
  audit: boolean;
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
  trigger?: string;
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
  concurrency?: Concurrency;
  canEdit: boolean;
  git?: RunbookGit;
  notify: { channel: string; on: string[] }[];
  schedules: ScheduleSummary[];
  canRun: boolean;
  steps: Step[];
  env: EnvVar[];
  webhooks: WebhookSummary[];
}

export type StepWhen = 'OnSuccess' | 'OnFailure' | 'Always';

export interface Step {
  name: string;
  script?: string;
  command?: string[];
  runbook?: string;
  params?: Record<string, string>;
  image?: string;
  serviceAccountName?: string;
  env?: EnvVar[];
  timeoutSeconds?: number;
  retries?: number;
  when?: StepWhen;
  continueOnError?: boolean;
}

export interface EnvVar {
  name: string;
  value?: string;
  secret?: { name: string; key: string };
}

export type StepPhase = 'Pending' | 'Running' | 'Succeeded' | 'Failed' | 'Skipped';

export interface StepStatus {
  name: string;
  phase?: StepPhase;
  reason?: string;
  message?: string;
  jobName?: string;
  podName?: string;
  runName?: string;
  exitCode?: number;
  attempts?: number;
  startTime?: string;
  completionTime?: string;
  outputs?: Record<string, string>;
}

export interface WebhookParam {
  name: string;
  value?: string;
  from?: string;
}

export interface WebhookSummary {
  namespace: string;
  name: string;
  runbook: string;
  path: string;
  params: WebhookParam[];
  forEach?: string;
  concurrencyPolicy: 'Allow' | 'Forbid';
  suspended: boolean;
  hasToken: boolean;
  lastCallTime?: string;
  lastRunName?: string;
  message?: string;
  gitPath?: string;
  canManage: boolean;
}

export interface WebhookToken {
  token: string;
  hash: string;
  /** False for webhooks from Git: the hash must be committed first. */
  applied: boolean;
}

export interface APIToken {
  id: string;
  name: string;
  createdAt: string;
  lastUsed?: string;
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
  webhook?: { namespace: string; name: string };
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
  steps: StepStatus[];
  secretParams?: string[];
  parent?: { run: string; step: string; depth: number };
}

export const finished = (p: Phase) => p === 'Succeeded' || p === 'Failed';
