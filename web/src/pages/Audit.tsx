import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { Link } from 'react-router';
import { api } from '../api';
import { Empty, ErrorNote, Loading, PageHeader } from '../components/ui';
import { absolute, relative } from '../format';
import type { AuditEntry } from '../types';

const labels: Record<string, string> = {
  login: 'logged in',
  run: 'started',
  rerun: 'started again',
  cancel: 'cancelled',
  approve: 'approved',
  reject: 'rejected',
  edit: 'edited runbook',
  'create-runbook': 'created runbook',
  propose: 'proposed a change to',
  sync: 'synced project',
  'token-create': 'made API token',
  'token-delete': 'revoked API token',
  'webhook-token': 'made a token for webhook',
  webhook: 'called webhook',
  'create-webhook': 'created webhook',
  'edit-webhook': 'edited webhook',
  'delete-webhook': 'deleted webhook',
  'suspend-webhook': 'suspended webhook',
  'resume-webhook': 'resumed webhook',
  suspend: 'suspended schedule',
  resume: 'resumed schedule',
};

/** Links the target to its page when there is one. */
function Target({ e }: { e: AuditEntry }) {
  if (!e.target) return null;
  const [ns, name] = e.target.split('/');
  const run = ['run', 'rerun', 'cancel', 'approve', 'reject'].includes(e.action) && e.outcome === 'ok';
  const runbook = ['edit', 'create-runbook'].includes(e.action);
  const to = name && run ? `/runs/${ns}/${name}` : name && runbook ? `/runbooks/${ns}/${name}` : null;
  const text = <span className="font-mono text-xs">{e.target}</span>;
  return to ? (
    <Link to={to} className="text-ink-800 hover:underline dark:text-ink-100">
      {text}
    </Link>
  ) : (
    <span className="text-ink-800 dark:text-ink-100">{text}</span>
  );
}

export function Audit() {
  const [project, setProject] = useState('');
  const [query, setQuery] = useState('');
  const entries = useQuery({ queryKey: ['audit', project], queryFn: () => api.audit(project), refetchInterval: 15_000 });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, staleTime: 30_000 });
  const q = query.trim().toLowerCase();
  const shown = entries.data?.filter(
    (e) => !q || [e.user, e.action, e.target, ...Object.values(e.details ?? {})].some((x) => x?.toLowerCase().includes(q)),
  );

  return (
    <>
      <PageHeader title="Audit log" />
      <p className="-mt-5 mb-6 max-w-2xl text-ink-600 dark:text-ink-300">
        Who started, approved, cancelled or changed what, newest first. You see the projects you administer; logins and tokens
        only show to global admins. The last few thousand entries are kept.
      </p>
      <div className="mb-5 flex flex-wrap gap-3">
        <label className="text-sm">
          <span className="sr-only">Project</span>
          <select
            value={project}
            onChange={(e) => setProject(e.target.value)}
            className="rounded-lg border border-ink-200 bg-white px-3 py-1.5 text-sm dark:border-ink-700 dark:bg-ink-900"
          >
            <option value="">All projects</option>
            {projects.data?.map((p) => (
              <option key={p.namespace} value={p.namespace}>
                {p.name}
              </option>
            ))}
          </select>
        </label>
        <label className="min-w-60 flex-1 text-sm sm:max-w-sm">
          <span className="sr-only">Filter</span>
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder="Filter by user, action or target"
            className="w-full rounded-lg border border-ink-200 bg-white px-3 py-1.5 text-sm dark:border-ink-700 dark:bg-ink-900"
          />
        </label>
      </div>
      {entries.isPending && <Loading />}
      {entries.error && <ErrorNote error={entries.error} />}
      {shown?.length === 0 && <Empty title="Nothing yet">Actions show up here a few seconds after they happen.</Empty>}
      {shown && shown.length > 0 && (
        <div className="overflow-x-auto rounded-xl border border-ink-200 bg-white dark:border-ink-800 dark:bg-ink-900">
          <table className="w-full text-sm">
            <thead className="border-b border-ink-100 text-left text-xs text-ink-500 dark:border-ink-800 dark:text-ink-400">
              <tr>
                <th className="px-4 py-2.5 font-medium">When</th>
                <th className="px-4 py-2.5 font-medium">Who</th>
                <th className="px-4 py-2.5 font-medium">What</th>
                <th className="px-4 py-2.5 font-medium">Details</th>
              </tr>
            </thead>
            <tbody className="divide-y divide-ink-100 dark:divide-ink-800">
              {shown.map((e, i) => (
                <tr key={i} className={e.outcome === 'ok' ? '' : 'bg-rose-500/5'}>
                  <td className="px-4 py-2.5 whitespace-nowrap text-ink-500 dark:text-ink-400" title={absolute(e.time)}>
                    {relative(e.time)}
                  </td>
                  <td className="px-4 py-2.5 whitespace-nowrap text-ink-800 dark:text-ink-100">{e.user || '—'}</td>
                  <td className="px-4 py-2.5">
                    {e.outcome !== 'ok' && (
                      <span className="mr-1.5 rounded bg-rose-500/10 px-1.5 py-0.5 text-xs font-medium text-rose-700 dark:text-rose-400">
                        {e.outcome}
                      </span>
                    )}
                    <span className="text-ink-600 dark:text-ink-300">{labels[e.action] ?? e.action}</span> <Target e={e} />
                  </td>
                  <td className="px-4 py-2.5 text-xs text-ink-500 dark:text-ink-400">
                    {Object.entries(e.details ?? {}).map(([k, v]) => (
                      <span key={k} className="mr-3 inline-block">
                        {k}:{' '}
                        {k === 'pullRequest' && v.startsWith('https://') ? (
                          <a href={v} target="_blank" rel="noreferrer" className="underline">
                            {v.replace(/^https:\/\/github\.com\//, '')}
                          </a>
                        ) : (
                          <span className="text-ink-700 dark:text-ink-200">{v}</span>
                        )}
                      </span>
                    ))}
                  </td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
    </>
  );
}
