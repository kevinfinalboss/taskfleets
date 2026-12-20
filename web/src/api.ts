import type {
  APIToken,
  Approval,
  AuditEntry,
  Choices,
  Me,
  Project,
  RunbookDetail,
  RunbookSummary,
  RunDetail,
  RunSummary,
  SaveResult,
  ScheduleSummary,
  Source,
  SyncProblem,
  WebhookSummary,
  WebhookToken,
} from './types';

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
    public problems: SyncProblem[] = [],
  ) {
    super(message);
  }
}

async function request<T>(method: string, path: string, body?: unknown): Promise<T> {
  const res = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (res.status === 204 || res.status === 202) return undefined as T;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, data.error ?? `request failed (${res.status})`, data.problems ?? []);
  return data as T;
}

const enc = encodeURIComponent;

export const api = {
  me: () => request<Me>('GET', '/api/me'),
  login: (username: string, password: string) => request<Me>('POST', '/api/login', { username, password }),
  logout: () => request<void>('POST', '/api/logout'),
  projects: () => request<Project[]>('GET', '/api/projects'),
  runbooks: () => request<RunbookSummary[]>('GET', '/api/runbooks'),
  runbook: (ns: string, name: string) => request<RunbookDetail>('GET', `/api/runbooks/${enc(ns)}/${enc(name)}`),
  startRun: (ns: string, name: string, params: Record<string, string>, secretParams: Record<string, string> = {}) =>
    request<{ namespace: string; name: string }>('POST', `/api/runbooks/${enc(ns)}/${enc(name)}/runs`, { params, secretParams }),
  runs: (filters: { phase?: string; runbook?: string } = {}) => {
    const q = new URLSearchParams(Object.entries(filters).filter(([, v]) => v) as [string, string][]);
    return request<RunSummary[]>('GET', `/api/runs${q.size ? `?${q}` : ''}`);
  },
  run: (ns: string, name: string) => request<RunDetail>('GET', `/api/runs/${enc(ns)}/${enc(name)}`),
  rerun: (ns: string, name: string) =>
    request<{ namespace: string; name: string }>('POST', `/api/runs/${enc(ns)}/${enc(name)}/rerun`, {}),
  approve: (ns: string, name: string, comment: string) =>
    request<void>('POST', `/api/runs/${enc(ns)}/${enc(name)}/approve`, { comment }),
  reject: (ns: string, name: string, comment: string) =>
    request<void>('POST', `/api/runs/${enc(ns)}/${enc(name)}/reject`, { comment }),
  cancel: (ns: string, name: string) => request<void>('POST', `/api/runs/${enc(ns)}/${enc(name)}/cancel`, {}),
  approvals: () => request<Approval[]>('GET', '/api/approvals'),
  schedules: () => request<ScheduleSummary[]>('GET', '/api/schedules'),
  setSuspended: (ns: string, name: string, suspend: boolean) =>
    request<void>('POST', `/api/schedules/${enc(ns)}/${enc(name)}/${suspend ? 'suspend' : 'resume'}`, {}),
  syncProject: (ns: string) => request<void>('POST', `/api/projects/${enc(ns)}/sync`, {}),
  source: (ns: string, name: string) => request<Source>('GET', `/api/runbooks/${enc(ns)}/${enc(name)}/source`),
  saveSource: (ns: string, name: string, body: { yaml: string; message: string; sha?: string }) =>
    request<SaveResult>('PUT', `/api/runbooks/${enc(ns)}/${enc(name)}/source`, body),
  createRunbook: (ns: string, body: { yaml: string; message: string }) =>
    request<SaveResult>('POST', `/api/projects/${enc(ns)}/runbooks`, body),
  logsUrl: (ns: string, name: string, step?: string) =>
    `/api/runs/${enc(ns)}/${enc(name)}/logs${step ? `?step=${enc(step)}` : ''}`,
  choices: (ns: string, name: string, param: string, values: Record<string, string>) => {
    const q = new URLSearchParams(Object.entries(values).filter(([, v]) => v !== ''));
    return request<Choices>('GET', `/api/runbooks/${enc(ns)}/${enc(name)}/params/${enc(param)}/choices${q.size ? `?${q}` : ''}`);
  },
  audit: (project?: string) => request<AuditEntry[]>('GET', `/api/audit${project ? `?project=${enc(project)}` : ''}`),
  webhooks: () => request<WebhookSummary[]>('GET', '/api/webhooks'),
  webhookSource: (ns: string, name: string) => request<Source>('GET', `/api/webhooks/${enc(ns)}/${enc(name)}/source`),
  saveWebhookSource: (ns: string, name: string, body: { yaml: string; message: string; sha?: string }) =>
    request<SaveResult>('PUT', `/api/webhooks/${enc(ns)}/${enc(name)}/source`, body),
  createWebhook: (ns: string, body: { yaml: string; message: string }) =>
    request<SaveResult>('POST', `/api/projects/${enc(ns)}/webhooks`, body),
  deleteWebhook: (ns: string, name: string) => request<void>('DELETE', `/api/webhooks/${enc(ns)}/${enc(name)}`),
  setWebhookSuspended: (ns: string, name: string, suspend: boolean) =>
    request<void>('POST', `/api/webhooks/${enc(ns)}/${enc(name)}/${suspend ? 'suspend' : 'resume'}`, {}),
  webhookToken: (ns: string, name: string) => request<WebhookToken>('POST', `/api/webhooks/${enc(ns)}/${enc(name)}/token`, {}),
  tokens: () => request<APIToken[]>('GET', '/api/tokens'),
  createToken: (name: string) => request<APIToken & { token: string }>('POST', '/api/tokens', { name }),
  deleteToken: (id: string) => request<void>('DELETE', `/api/tokens/${enc(id)}`),
};
