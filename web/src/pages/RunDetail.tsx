import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, RotateCcw } from 'lucide-react';
import { Link, useNavigate, useParams } from 'react-router';
import { api } from '../api';
import { absolute, duration, relative } from '../format';
import { LogView } from '../components/LogView';
import { PhaseBadge } from '../components/PhaseBadge';
import { Button, ErrorNote, Loading, PageHeader } from '../components/ui';
import { finished } from '../types';

export function RunDetail() {
  const { ns = '', name = '' } = useParams();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const run = useQuery({
    queryKey: ['run', ns, name],
    queryFn: () => api.run(ns, name),
    refetchInterval: (q) => (q.state.data && finished(q.state.data.phase) ? false : 1_500),
  });
  const rerun = useMutation({
    mutationFn: () => api.rerun(ns, name),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: ['runs'] });
      navigate(`/runs/${r.namespace}/${r.name}`);
    },
  });

  const back = (
    <Link to="/runs" className="mb-3 inline-flex items-center gap-1.5 text-sm text-ink-500 hover:text-ink-900 dark:text-ink-400 dark:hover:text-ink-50">
      <ArrowLeft className="size-4" aria-hidden /> Runs
    </Link>
  );

  if (run.isPending) return <Loading />;
  if (run.error) return (<>{back}<ErrorNote error={run.error} /></>);
  const r = run.data;
  const done = finished(r.phase);
  const params = Object.entries(r.params).sort(([a], [b]) => a.localeCompare(b));

  return (
    <>
      <PageHeader title={<span className="font-mono text-xl">{r.name}</span>} back={back}>
        {done && (
          <Button onClick={() => rerun.mutate()} disabled={rerun.isPending}>
            <RotateCcw className="size-4" aria-hidden />
            Run again
          </Button>
        )}
      </PageHeader>
      {rerun.error && (
        <div className="mb-6">
          <ErrorNote error={rerun.error} />
        </div>
      )}

      <dl className="mb-6 grid grid-cols-2 gap-x-8 gap-y-4 text-sm sm:grid-cols-4">
        <div>
          <dt className="text-ink-500 dark:text-ink-400">Status</dt>
          <dd className="mt-1">
            <PhaseBadge phase={r.phase} reason={r.reason} />
          </dd>
        </div>
        <div>
          <dt className="text-ink-500 dark:text-ink-400">Runbook</dt>
          <dd className="mt-1">
            <Link to={`/runbooks/${r.namespace}/${r.runbook}`} className="font-medium text-ink-900 hover:underline dark:text-ink-50">
              {r.runbook}
            </Link>
          </dd>
        </div>
        <div>
          <dt className="text-ink-500 dark:text-ink-400">Started by</dt>
          <dd className="mt-1 text-ink-900 dark:text-ink-50" title={absolute(r.createdAt)}>
            {r.requestedBy || 'unknown'}, {relative(r.createdAt)}
          </dd>
        </div>
        <div>
          <dt className="text-ink-500 dark:text-ink-400">Took</dt>
          <dd className="mt-1 text-ink-900 tabular-nums dark:text-ink-50">
            {duration(r.startTime, r.completionTime)}
            {!done && r.startTime && <span className="text-ink-400"> so far</span>}
          </dd>
        </div>
      </dl>

      {r.phase === 'Failed' && r.message && (
        <p className="mb-6 rounded-lg border border-rose-500/30 bg-rose-500/8 px-4 py-3 text-sm text-rose-700 dark:text-rose-300">
          {r.message}
        </p>
      )}

      {params.length > 0 && (
        <div className="mb-6 flex flex-wrap gap-2">
          {params.map(([k, v]) => (
            <span
              key={k}
              className="inline-flex max-w-full items-center overflow-hidden rounded-md border border-ink-200 font-mono text-xs dark:border-ink-800"
            >
              <span className="bg-ink-100 px-2 py-1 text-ink-500 dark:bg-ink-850 dark:text-ink-400">{k}</span>
              <span className="truncate px-2 py-1 text-ink-800 dark:text-ink-100">{v}</span>
            </span>
          ))}
        </div>
      )}

      {r.reason === 'InvalidParams' || r.reason === 'RunbookNotFound' ? null : (
        <LogView url={api.logsUrl(r.namespace, r.name)} live={!done} />
      )}
    </>
  );
}
