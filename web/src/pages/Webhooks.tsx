import { useQuery } from '@tanstack/react-query';
import { api } from '../api';
import { WebhookList } from '../components/WebhookList';
import { Empty, ErrorNote, Loading, PageHeader } from '../components/ui';

export function Webhooks() {
  const hooks = useQuery({ queryKey: ['webhooks'], queryFn: api.webhooks, refetchInterval: 15_000 });

  return (
    <>
      <PageHeader title="Webhooks" />
      <p className="-mt-5 mb-8 max-w-2xl text-ink-600 dark:text-ink-300">
        A webhook starts runs when something calls its URL with its token, such as Alertmanager or a CI job. Params come from
        the request body.
      </p>
      {hooks.isPending && <Loading />}
      {hooks.error && <ErrorNote error={hooks.error} />}
      {hooks.data?.length === 0 && (
        <Empty title="No webhooks">
          Add a <code className="font-mono">Webhook</code> next to your runbooks to start them from an alert or a pipeline.
        </Empty>
      )}
      {hooks.data && hooks.data.length > 0 && <WebhookList hooks={hooks.data} />}
    </>
  );
}
