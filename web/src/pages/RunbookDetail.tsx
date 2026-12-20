import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Bell, ChevronRight, Clock, GitBranch, Hand, KeyRound, Layers, Package, Pencil } from 'lucide-react';
import { Link, useNavigate, useParams } from 'react-router';
import { api } from '../api';
import { splitFolder } from '../folders';
import { ParamForm } from '../components/ParamForm';
import { RunTable } from '../components/RunTable';
import { ScheduleList } from '../components/ScheduleList';
import { EnvList, StepPlan } from '../components/Steps';
import { WebhookList } from '../components/WebhookList';
import { Empty, ErrorNote, Loading, PageHeader, Tag } from '../components/ui';

function eventLabel(e: string) {
  return e === 'AwaitingApproval' ? 'approval' : e.toLowerCase();
}

function seconds(s: number) {
  if (s % 3600 === 0) return `${s / 3600}h`;
  if (s % 60 === 0) return `${s / 60} min`;
  return `${s}s`;
}

export function RunbookDetail() {
  const { ns = '', name = '' } = useParams();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const rb = useQuery({ queryKey: ['runbook', ns, name], queryFn: () => api.runbook(ns, name), refetchInterval: 5_000 });
  const start = useMutation({
    mutationFn: ({ values, secrets }: { values: Record<string, string>; secrets: Record<string, string> }) =>
      api.startRun(ns, name, values, secrets),
    onSuccess: (run) => {
      qc.invalidateQueries({ queryKey: ['runs'] });
      navigate(`/runs/${run.namespace}/${run.name}`);
    },
  });

  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, staleTime: 30_000 });
  const project = projects.data?.find((p) => p.namespace === ns);
  const crumbs = [
    { label: 'Runbooks', to: '/' },
    ...((projects.data?.length ?? 0) > 1 ? [{ label: project?.name ?? ns, to: `/?project=${encodeURIComponent(ns)}` }] : []),
    ...splitFolder(rb.data?.folder).map((part, i, parts) => {
      const q = new URLSearchParams({ ...((projects.data?.length ?? 0) > 1 ? { project: ns } : {}), folder: parts.slice(0, i + 1).join('/') });
      return { label: part, to: `/?${q}` };
    }),
  ];
  const back = (
    <nav aria-label="Breadcrumb" className="mb-3 flex flex-wrap items-center gap-1 text-sm text-ink-500 dark:text-ink-400">
      {crumbs.map((c, i) => (
        <span key={c.to} className="flex items-center gap-1">
          {i > 0 && <ChevronRight className="size-3.5 text-ink-300 dark:text-ink-600" aria-hidden />}
          <Link to={c.to} className="hover:text-ink-900 hover:underline dark:hover:text-ink-50">
            {c.label}
          </Link>
        </span>
      ))}
    </nav>
  );

  if (rb.isPending) return <Loading />;
  if (rb.error) return (<>{back}<ErrorNote error={rb.error} /></>);
  const r = rb.data;

  return (
    <>
      <PageHeader title={r.name} back={back}>
        {r.tags.map((t) => (
          <Tag key={t}>{t}</Tag>
        ))}
        {r.canEdit && (
          <Link
            to={`/runbooks/${ns}/${name}/edit`}
            className="ml-2 inline-flex items-center gap-1.5 rounded-lg border border-ink-200 bg-white px-3 py-1.5 text-sm font-medium text-ink-700 hover:bg-ink-50 dark:border-ink-700 dark:bg-ink-850 dark:text-ink-200 dark:hover:bg-ink-800"
          >
            <Pencil className="size-3.5" aria-hidden /> Edit
          </Link>
        )}
      </PageHeader>
      {r.description && <p className="-mt-5 mb-8 max-w-2xl text-ink-600 dark:text-ink-300">{r.description}</p>}

      <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,1.15fr)]">
        <section aria-labelledby="run-heading" className="rounded-xl border border-ink-200 bg-white p-6 dark:border-ink-800 dark:bg-ink-900">
          <h2 id="run-heading" className="mb-5 font-semibold text-ink-900 dark:text-ink-50">
            Run it
          </h2>
          {r.approval?.required && (
            <p className="-mt-2 mb-5 flex gap-2 rounded-lg bg-amber-500/8 px-3 py-2 text-sm text-amber-800 dark:text-amber-300">
              <Hand className="mt-0.5 size-4 shrink-0" aria-hidden />
              <span>
                Runs wait for approval
                {r.approval.approvers?.length ? ` from ${r.approval.approvers.join(', ')} or an admin` : ' from an admin'}.
              </span>
            </p>
          )}
          {r.concurrency && r.concurrency.policy !== 'Allow' && (
            <p className="-mt-2 mb-5 flex gap-2 rounded-lg bg-signal-500/8 px-3 py-2 text-sm text-signal-800 dark:text-signal-300">
              <Layers className="mt-0.5 size-4 shrink-0" aria-hidden />
              <span>
                One run at a time
                {r.concurrency.keyParams?.length ? ` for each ${r.concurrency.keyParams.join(' and ')}` : ''}:{' '}
                {r.concurrency.policy === 'Queue' ? 'a new run waits for the one going.' : 'a new run is refused while one is going.'}
              </span>
            </p>
          )}
          {r.canRun ? (
            <ParamForm runbook={r} params={r.params} onSubmit={(values, secrets) => start.mutate({ values, secrets })} pending={start.isPending} error={start.error} />
          ) : (
            <p className="text-sm text-ink-500 dark:text-ink-400">You can look, but your role does not let you start runs.</p>
          )}
        </section>

        <section aria-labelledby="what-heading" className="min-w-0">
          <h2 id="what-heading" className="mb-3 font-semibold text-ink-900 dark:text-ink-50">
            What it runs
            {r.steps.length > 0 && <span className="ml-2 text-sm font-normal text-ink-400">{r.steps.length} steps, in order</span>}
          </h2>
          {r.steps.length > 0 ? (
            <StepPlan ns={r.namespace} steps={r.steps} />
          ) : (
            <pre className="max-h-80 overflow-auto rounded-xl bg-ink-900 p-4 font-mono text-[13px] leading-relaxed text-ink-100 dark:bg-ink-950 dark:ring-1 dark:ring-ink-800">
              {r.script ?? r.command?.join(' ')}
            </pre>
          )}
          {r.env.length > 0 && (
            <div className="mt-4">
              <h3 className="mb-1.5 text-sm text-ink-500 dark:text-ink-400">Variables</h3>
              <EnvList env={r.env} />
            </div>
          )}
          <dl className="mt-4 grid gap-x-6 gap-y-3 text-sm sm:grid-cols-3">
            <div>
              <dt className="flex items-center gap-1.5 text-ink-500 dark:text-ink-400">
                <KeyRound className="size-3.5" aria-hidden /> Permissions
              </dt>
              <dd className="mt-0.5 text-ink-800 dark:text-ink-100">{r.serviceAccountName || 'No API access'}</dd>
            </div>
            <div>
              <dt className="flex items-center gap-1.5 text-ink-500 dark:text-ink-400">
                <Clock className="size-3.5" aria-hidden /> Stops after
              </dt>
              <dd className="mt-0.5 text-ink-800 dark:text-ink-100">{seconds(r.timeoutSeconds)}</dd>
            </div>
            <div className="min-w-0">
              <dt className="flex items-center gap-1.5 text-ink-500 dark:text-ink-400">
                <Package className="size-3.5" aria-hidden /> Image
              </dt>
              <dd className="mt-0.5 truncate text-ink-800 dark:text-ink-100" title={r.image}>
                {r.image || 'Runner image'}
              </dd>
            </div>
            {r.git && (
              <div className="min-w-0 sm:col-span-3">
                <dt className="flex items-center gap-1.5 text-ink-500 dark:text-ink-400">
                  <GitBranch className="size-3.5" aria-hidden /> Managed in Git
                </dt>
                <dd className="mt-0.5 truncate">
                  <a href={r.git.url} target="_blank" rel="noreferrer" className="font-mono text-xs text-ink-800 underline dark:text-ink-100">
                    {r.git.path}
                  </a>
                  {r.git.commit && <span className="ml-2 text-xs text-ink-400">at {r.git.commit.slice(0, 7)}</span>}
                </dd>
              </div>
            )}
            {r.notify.length > 0 && (
              <div className="sm:col-span-3">
                <dt className="flex items-center gap-1.5 text-ink-500 dark:text-ink-400">
                  <Bell className="size-3.5" aria-hidden /> Notifies
                </dt>
                <dd className="mt-0.5 text-ink-800 dark:text-ink-100">
                  {r.notify.map((n) => `${n.channel} (${n.on.map(eventLabel).join(', ')})`).join(' · ')}
                </dd>
              </div>
            )}
          </dl>
        </section>
      </div>

      {r.webhooks.length > 0 && (
        <section aria-labelledby="webhooks-heading" className="mt-12">
          <h2 id="webhooks-heading" className="mb-3 font-semibold text-ink-900 dark:text-ink-50">
            Webhooks
          </h2>
          <WebhookList hooks={r.webhooks} showRunbook={false} />
        </section>
      )}

      {r.schedules.length > 0 && (
        <section aria-labelledby="schedules-heading" className="mt-12">
          <h2 id="schedules-heading" className="mb-3 font-semibold text-ink-900 dark:text-ink-50">
            Schedules
          </h2>
          <ScheduleList schedules={r.schedules} showRunbook={false} />
        </section>
      )}

      <section aria-labelledby="history-heading" className="mt-12">
        <h2 id="history-heading" className="mb-3 font-semibold text-ink-900 dark:text-ink-50">
          Recent runs
          <span className="ml-2 text-sm font-normal text-ink-400">keeps the last {r.historyLimit}</span>
        </h2>
        {r.runs.length === 0 ? (
          <Empty title="Not run yet">{r.canRun ? 'Fill in the form above to start the first run.' : 'Nobody has run it yet.'}</Empty>
        ) : (
          <RunTable runs={r.runs} showRunbook={false} />
        )}
      </section>
    </>
  );
}
