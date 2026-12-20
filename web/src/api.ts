import type { Approval, Me, Project, ScheduleSummary, RunbookDetail, RunbookSummary, RunDetail, RunSummary } from './types';

export class ApiError extends Error {
  constructor(
    public status: number,
    message: string,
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
  if (res.status === 204) return undefined as T;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) throw new ApiError(res.status, data.error ?? `request failed (${res.status})`);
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
  startRun: (ns: string, name: string, params: Record<string, string>) =>
    request<{ namespace: string; name: string }>('POST', `/api/runbooks/${enc(ns)}/${enc(name)}/runs`, { params }),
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
  logsUrl: (ns: string, name: string) => `/api/runs/${enc(ns)}/${enc(name)}/logs`,
};
