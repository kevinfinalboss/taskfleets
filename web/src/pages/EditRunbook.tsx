import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { AlertTriangle, ExternalLink, GitPullRequest } from 'lucide-react';
import { useEffect, useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router';
import { ApiError, api } from '../api';
import { Button, ErrorNote, Loading, PageHeader } from '../components/ui';
import type { PullRequest } from '../types';

const template = `apiVersion: taskfleets.com/v1alpha1
kind: Runbook
metadata:
  name: my-runbook
spec:
  description: What it does, in one line
  # folder: database/backups   # where it shows in the catalog
  tags: []
  params:
    - name: target
      description: What to act on
      required: true
  script: |
    echo "working on $TF_PARAM_TARGET"
`;

const webhookTemplate = `apiVersion: taskfleets.com/v1alpha1
kind: Webhook
metadata:
  name: my-webhook
spec:
  runbookRef: my-runbook
  # forEach: '{.alerts[?(@.status=="firing")]}'   # a run per item, up to ten
  params:
    - name: target
      from: '{.labels.deployment}'   # JSONPath into the request body
  # concurrencyPolicy: Forbid        # skip calls while a run with the same params goes
`;

function Problems({ error }: { error: unknown }) {
  if (!(error instanceof ApiError) || error.problems.length === 0) return error ? <ErrorNote error={error} /> : null;
  return (
    <div role="alert" className="rounded-lg border border-rose-500/30 bg-rose-500/8 px-4 py-3 text-sm text-rose-700 dark:text-rose-300">
      <p className="flex items-center gap-2 font-medium">
        <AlertTriangle className="size-4" aria-hidden /> {error.message}
      </p>
      <ul className="mt-2 list-disc space-y-1 pl-6">
        {error.problems.map((p, i) => (
          <li key={i}>
            {p.object && <span className="font-medium">{p.object}: </span>}
            {p.message}
          </li>
        ))}
      </ul>
    </div>
  );
}

function Proposed({ pr, back }: { pr: PullRequest; back: string }) {
  return (
    <div className="mx-auto max-w-xl rounded-xl border border-emerald-500/30 bg-emerald-500/5 px-6 py-10 text-center">
      <GitPullRequest className="mx-auto size-8 text-emerald-600 dark:text-emerald-400" aria-hidden />
      <h2 className="mt-3 text-lg font-semibold text-ink-900 dark:text-ink-50">Pull request opened</h2>
      <p className="mt-2 text-sm text-ink-600 dark:text-ink-300">
        This project is managed in Git, so nothing changed yet. Once someone reviews and merges it, taskfleets applies it at the next sync.
      </p>
      <div className="mt-6 flex justify-center gap-2">
        <a
          href={pr.url}
          target="_blank"
          rel="noreferrer"
          className="inline-flex items-center gap-2 rounded-lg bg-signal-600 px-3.5 py-2 text-sm font-medium text-white hover:bg-signal-700 dark:bg-signal-500 dark:text-ink-950 dark:hover:bg-signal-400"
        >
          #{pr.number} {pr.title} <ExternalLink className="size-3.5" aria-hidden />
        </a>
        <Link to={back} className="rounded-lg px-3.5 py-2 text-sm font-medium text-ink-600 hover:bg-ink-100 dark:text-ink-300 dark:hover:bg-ink-800">
          Back
        </Link>
      </div>
    </div>
  );
}

export function EditRunbook({ kind = 'runbook' }: { kind?: 'runbook' | 'webhook' }) {
  const { ns = '', name } = useParams();
  const creating = !name;
  const hook = kind === 'webhook';
  const navigate = useNavigate();
  const qc = useQueryClient();
  const source = useQuery({
    queryKey: ['source', kind, ns, name],
    queryFn: () => (hook ? api.webhookSource(ns, name ?? '') : api.source(ns, name ?? '')),
    enabled: !creating,
    staleTime: Infinity,
  });
  const projects = useQuery({ queryKey: ['projects'], queryFn: api.projects, staleTime: 30_000 });
  const project = projects.data?.find((p) => p.namespace === ns);
  const [yaml, setYaml] = useState(creating ? (hook ? webhookTemplate : template) : '');
  const [message, setMessage] = useState('');
  const [pr, setPr] = useState<PullRequest>();

  useEffect(() => {
    if (source.data) setYaml(source.data.yaml);
  }, [source.data]);

  const repository = creating
    ? project?.git?.url.replace(/^https:\/\/github\.com\//, '').replace(/\/$/, '')
    : source.data?.git?.repository;
  const viaGit = Boolean(repository);
  const back = hook ? '/webhooks' : creating ? `/?project=${encodeURIComponent(ns)}` : `/runbooks/${ns}/${name}`;
  const save = useMutation({
    mutationFn: () => {
      const sha = source.data?.git?.sha;
      if (hook) return creating ? api.createWebhook(ns, { yaml, message }) : api.saveWebhookSource(ns, name, { yaml, message, sha });
      return creating ? api.createRunbook(ns, { yaml, message }) : api.saveSource(ns, name, { yaml, message, sha });
    },
    onSuccess: (res) => {
      qc.invalidateQueries({ queryKey: ['projects'] });
      qc.invalidateQueries({ queryKey: ['runbooks'] });
      if (res.pullRequest) {
        setPr(res.pullRequest);
        return;
      }
      qc.invalidateQueries({ queryKey: ['runbook', ns] });
      qc.removeQueries({ queryKey: ['source', kind, ns] });
      qc.invalidateQueries({ queryKey: ['webhooks'] });
      if (res.webhook) navigate('/webhooks');
      if (res.runbook) navigate(`/runbooks/${res.runbook.namespace}/${res.runbook.name}`);
    },
  });

  const noun = hook ? 'webhook' : 'runbook';
  const title = creating ? `New ${noun} in ${project?.name ?? ns}` : `Edit ${name}`;
  const header = (
    <PageHeader
      title={title}
      back={
        <Link to={back} className="mb-3 inline-block text-sm text-ink-500 hover:text-ink-900 hover:underline dark:text-ink-400 dark:hover:text-ink-50">
          ← Back
        </Link>
      }
    />
  );
  if (pr) return (<>{header}<Proposed pr={pr} back={back} /></>);
  if (!creating && source.isPending) return (<>{header}<Loading /></>);
  if (!creating && source.error) return (<>{header}<ErrorNote error={source.error} /></>);

  return (
    <>
      {header}
      <p className="-mt-5 mb-6 max-w-3xl text-sm text-ink-500 dark:text-ink-400">
        {viaGit ? (
          <>
            This project is managed in Git. Saving opens a pull request on{' '}
            <span className="font-medium text-ink-700 dark:text-ink-200">{repository}</span>
            {source.data?.git && (
              <>
                {' '}
                for{' '}
                <a href={source.data.git.url} target="_blank" rel="noreferrer" className="font-mono text-xs underline">
                  {source.data.git.path}
                </a>
              </>
            )}
            ; the change goes live once it is merged.
          </>
        ) : hook ? (
          creating ? (
            'Saving creates the webhook right away. Make its token on the Webhooks page afterwards: calls are refused until it has one.'
          ) : (
            'Saving changes the webhook right away. Leave tokenHash out to keep the current token.'
          )
        ) : creating ? (
          'Saving creates the runbook in this project right away. The folder in the file decides where it shows in the catalog.'
        ) : (
          'Saving changes the runbook right away. Runs already started keep the version they started with.'
        )}
      </p>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          save.mutate();
        }}
        className="space-y-4"
      >
        <label className="block">
          <span className="sr-only">{hook ? 'Webhook' : 'Runbook'} YAML</span>
          <textarea
            value={yaml}
            onChange={(e) => setYaml(e.target.value)}
            spellCheck={false}
            rows={Math.min(36, Math.max(16, yaml.split('\n').length + 2))}
            onKeyDown={(e) => {
              if (e.key === 'Tab' && !e.shiftKey) {
                e.preventDefault();
                const t = e.currentTarget;
                const { selectionStart: a, selectionEnd: b } = t;
                setYaml(yaml.slice(0, a) + '  ' + yaml.slice(b));
                requestAnimationFrame(() => t.setSelectionRange(a + 2, a + 2));
              }
            }}
            className="w-full rounded-xl border border-ink-200 bg-ink-900 p-4 font-mono text-[13px] leading-relaxed text-ink-100 focus:border-signal-500 focus:ring-2 focus:ring-signal-500/20 focus:outline-none dark:border-ink-800 dark:bg-ink-950"
          />
        </label>
        {viaGit && (
          <label className="block max-w-2xl">
            <span className="text-sm font-medium text-ink-700 dark:text-ink-200">What changed</span>
            <input
              value={message}
              onChange={(e) => setMessage(e.target.value)}
              maxLength={200}
              placeholder={creating ? `Add ${noun} …` : `Edit ${noun} ${name}`}
              className="mt-1 w-full rounded-lg border border-ink-200 bg-white px-3 py-2 text-sm focus:border-signal-500 focus:ring-2 focus:ring-signal-500/20 focus:outline-none dark:border-ink-700 dark:bg-ink-900"
            />
            <span className="mt-1 block text-xs text-ink-400">The title of the pull request.</span>
          </label>
        )}
        <Problems error={save.error} />
        <div className="flex gap-2">
          <Button type="submit" variant="primary" disabled={save.isPending || !yaml.trim()}>
            {viaGit ? <GitPullRequest className="size-4" aria-hidden /> : null}
            {save.isPending ? 'Saving…' : viaGit ? 'Open pull request' : creating ? `Create ${noun}` : 'Save'}
          </Button>
          <Link to={back} className="rounded-lg px-3.5 py-2 text-sm font-medium text-ink-600 hover:bg-ink-100 dark:text-ink-300 dark:hover:bg-ink-800">
            Cancel
          </Link>
        </div>
      </form>
    </>
  );
}
