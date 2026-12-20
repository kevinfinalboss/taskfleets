import { useQuery } from '@tanstack/react-query';
import { Link } from 'react-router';
import { api } from '../api';
import { Decide } from '../components/Decide';
import { Empty, ErrorNote, Loading, PageHeader } from '../components/ui';
import { absolute, relative } from '../format';

export function Approvals() {
  const approvals = useQuery({ queryKey: ['approvals'], queryFn: api.approvals, refetchInterval: 5_000 });

  return (
    <>
      <PageHeader title="Approvals" />
      {approvals.isPending && <Loading />}
      {approvals.error && <ErrorNote error={approvals.error} />}
      {approvals.data?.length === 0 && (
        <Empty title="Nothing waiting">Runs of runbooks that need approval wait here until someone decides.</Empty>
      )}
      <ul className="space-y-4">
        {approvals.data?.map((a) => {
          const params = Object.entries(a.params).sort(([x], [y]) => x.localeCompare(y));
          return (
            <li key={`${a.namespace}/${a.name}`} className="rounded-xl border border-ink-200 bg-white p-5 dark:border-ink-800 dark:bg-ink-900">
              <div className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1">
                <p className="text-ink-900 dark:text-ink-50">
                  <span className="font-medium">{a.requestedBy || 'Someone'}</span>
                  <span className="text-ink-500 dark:text-ink-400"> wants to run </span>
                  <Link to={`/runbooks/${a.namespace}/${a.runbook}`} className="font-medium hover:underline">
                    {a.runbook}
                  </Link>
                </p>
                <p className="text-sm text-ink-500 dark:text-ink-400">
                  <Link to={`/runs/${a.namespace}/${a.name}`} className="font-mono text-[13px] hover:underline">
                    {a.name}
                  </Link>
                  {' · '}
                  <span title={absolute(a.createdAt)}>asked {relative(a.createdAt)}</span>
                </p>
              </div>
              {params.length > 0 && (
                <dl className="mt-3 grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 font-mono text-[13px]">
                  {params.map(([k, v]) => (
                    <div key={k} className="contents">
                      <dt className="text-ink-500 dark:text-ink-400">{k}</dt>
                      <dd className="break-all text-ink-800 dark:text-ink-100">{v || <span className="text-ink-400">empty</span>}</dd>
                    </div>
                  ))}
                </dl>
              )}
              <div className="mt-4 border-t border-ink-100 pt-4 dark:border-ink-800">
                {a.canApprove ? (
                  <Decide ns={a.namespace} name={a.name} compact />
                ) : (
                  <p className="text-sm text-ink-500 dark:text-ink-400">{capitalize(a.why ?? 'You cannot decide on this run.')}</p>
                )}
              </div>
            </li>
          );
        })}
      </ul>
    </>
  );
}

function capitalize(s: string) {
  return s.charAt(0).toUpperCase() + s.slice(1) + (s.endsWith('.') ? '' : '.');
}
