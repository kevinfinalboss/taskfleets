import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, Ban, RotateCcw } from 'lucide-react';
import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { api } from '../api';
import { absolute, duration, relative } from '../format';
import { Decide } from '../components/Decide';
import { LogView } from '../components/LogView';
import { PhaseBadge } from '../components/PhaseBadge';
import { StepTimeline } from '../components/Steps';
import { Button, ErrorNote, Loading, PageHeader } from '../components/ui';
import { finished } from '../types';

export function RunDetail() {
  const { ns = '', name = '' } = useParams();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const [step, setStep] = useState('');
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

  const cancel = useMutation({
    mutationFn: () => api.cancel(ns, name),
    onSuccess: () => {
      qc.invalidateQueries({ queryKey: ['run', ns, name] });
      qc.invalidateQueries({ queryKey: ['approvals'] });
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
        {r.canCancel && (
          <Button
            onClick={() => {
              if (confirm(r.phase === 'Running' ? 'Stop this run? Its pod will be deleted.' : 'Cancel this run?')) cancel.mutate();
            }}
            disabled={cancel.isPending}
          >
            <Ban className="size-4" aria-hidden />
            {r.phase === 'Running' ? 'Stop' : 'Cancel'}
          </Button>
        )}
        {done && r.canRerun && (
          <Button onClick={() => rerun.mutate()} disabled={rerun.isPending}>
            <RotateCcw className="size-4" aria-hidden />
            Run again
          </Button>
        )}
      </PageHeader>
      {(rerun.error || cancel.error) && (
        <div className="mb-6">
          <ErrorNote error={rerun.error ?? cancel.error} />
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
            {r.parent ? (
              <span className="block text-xs text-ink-500 dark:text-ink-400">
                step {r.parent.step} of{' '}
                <Link to={`/runs/${r.namespace}/${r.parent.run}`} className="hover:underline">
                  {r.parent.run}
                </Link>
              </span>
            ) : (
              r.trigger && <span className="block text-xs text-ink-500 dark:text-ink-400">{r.trigger}</span>
            )}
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

      {r.cancel && (
        <p className="mb-6 rounded-lg border border-ink-200 bg-ink-50 px-4 py-3 text-sm text-ink-700 dark:border-ink-800 dark:bg-ink-900 dark:text-ink-200">
          <span className="font-medium">{r.cancel.by}</span> cancelled it <span title={absolute(r.cancel.at)}>{relative(r.cancel.at)}</span>
          {!done && ', stopping…'}
        </p>
      )}

      {r.approval && (
        <div
          className={`mb-6 rounded-lg border px-4 py-3 text-sm ${
            r.approval.approved
              ? 'border-emerald-500/30 bg-emerald-500/8 text-emerald-800 dark:text-emerald-300'
              : 'border-rose-500/30 bg-rose-500/8 text-rose-700 dark:text-rose-300'
          }`}
        >
          <span className="font-medium">{r.approval.by}</span> {r.approval.approved ? 'approved' : 'rejected'} it{' '}
          <span title={absolute(r.approval.at)}>{relative(r.approval.at)}</span>
          {r.approval.comment && <q className="mt-1 block italic">{r.approval.comment}</q>}
        </div>
      )}

      {r.phase === 'AwaitingApproval' && (
        <section aria-labelledby="decide-heading" className="mb-6 rounded-xl border border-amber-500/30 bg-amber-500/6 p-5">
          <h2 id="decide-heading" className="font-semibold text-ink-900 dark:text-ink-50">
            This run needs approval
          </h2>
          {r.canApprove ? (
            <>
              <p className="mt-1 mb-4 text-sm text-ink-600 dark:text-ink-300">Check the parameters below, then decide.</p>
              <Decide ns={r.namespace} name={r.name} />
            </>
          ) : (
            <p className="mt-1 text-sm text-ink-600 dark:text-ink-300">It starts once an approver says yes.</p>
          )}
        </section>
      )}

      {r.phase === 'Failed' && r.message && r.reason !== 'Rejected' && r.reason !== 'Cancelled' && (
        <p className="mb-6 rounded-lg border border-rose-500/30 bg-rose-500/8 px-4 py-3 text-sm text-rose-700 dark:text-rose-300">
          {r.message}
        </p>
      )}

      {(params.length > 0 || (r.secretParams?.length ?? 0) > 0) && (
        <div className="mb-6 flex flex-wrap gap-2">
          {r.secretParams?.map((k) => (
            <span
              key={k}
              className="inline-flex max-w-full items-center overflow-hidden rounded-md border border-amber-500/30 font-mono text-xs"
              title="Secret: kept in a Secret owned by this run and hidden in the logs"
            >
              <span className="bg-amber-500/10 px-2 py-1 text-amber-700 dark:text-amber-400">{k}</span>
              <span className="px-2 py-1 text-ink-400">••••••</span>
            </span>
          ))}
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

      {r.steps.length > 1 && (
        <section aria-labelledby="steps-heading" className="mb-6">
          <h2 id="steps-heading" className="mb-3 font-semibold text-ink-900 dark:text-ink-50">
            Steps
          </h2>
          <StepTimeline ns={r.namespace} steps={r.steps} selected={step} onSelect={setStep} />
        </section>
      )}

      {r.phase === 'AwaitingApproval' || (!r.startTime && done) ? null : (
        <>
          {step && (
            <p className="mb-2 text-sm text-ink-500 dark:text-ink-400">
              Logs of step <span className="font-mono text-ink-800 dark:text-ink-100">{step}</span>{' '}
              <button type="button" onClick={() => setStep('')} className="ml-1 underline hover:text-ink-900 dark:hover:text-ink-50">
                show all
              </button>
            </p>
          )}
          <LogView url={api.logsUrl(r.namespace, r.name, step || undefined)} live={!done} />
        </>
      )}
    </>
  );
}
