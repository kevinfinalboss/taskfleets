import { useQuery } from '@tanstack/react-query';
import { Plus } from 'lucide-react';
import { Link } from 'react-router';
import { api } from '../api';
import { WebhookList } from '../components/WebhookList';
import { Empty, ErrorNote, Loading, PageHeader } from '../components/ui';

export function Webhooks() {
  const hooks = useQuery({ queryKey: ['webhooks'], queryFn: api.webhooks, refetchInterval: 15_000 });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, staleTime: 30_000 });
  const creatable = projects.data?.filter((p) => p.canCreate) ?? [];

  return (
    <>
      <PageHeader title="Webhooks">
        {creatable.map((p) => (
          <Link
            key={p.namespace}
            to={`/projects/${p.namespace}/new-webhook`}
            className="inline-flex items-center gap-1.5 rounded-lg bg-signal-600 px-3 py-1.5 text-sm font-medium text-white hover:bg-signal-700 dark:bg-signal-500 dark:text-ink-950 dark:hover:bg-signal-400"
          >
            <Plus className="size-4" aria-hidden />
            New webhook{creatable.length > 1 ? ` in ${p.name}` : ''}
          </Link>
        ))}
      </PageHeader>
      <p className="-mt-5 mb-8 max-w-2xl text-ink-600 dark:text-ink-300">
        A webhook starts runs when something calls its URL with its token, such as Alertmanager or a CI job. Params come from
        the request body.
      </p>
      {hooks.isPending && <Loading />}
      {hooks.error && <ErrorNote error={hooks.error} />}
      {hooks.data?.length === 0 && (
        <Empty title="No webhooks">
          Add a <code className="font-mono">Webhook</code> to start a runbook from an alert or a pipeline.
        </Empty>
      )}
      {hooks.data && hooks.data.length > 0 && <WebhookList hooks={hooks.data} />}
    </>
  );
}
