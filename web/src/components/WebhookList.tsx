import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Check, Copy, KeyRound, Pause, Pencil, Play, Trash2 } from 'lucide-react';
import { useState } from 'react';
import { Link } from 'react-router';
import { api } from '../api';
import { absolute, relative } from '../format';
import type { WebhookSummary, WebhookToken } from '../types';
import { ErrorNote } from './ui';

function CopyField({ label, value }: { label: string; value: string }) {
  const [copied, setCopied] = useState(false);
  return (
    <div>
      <div className="mb-1 text-xs text-ink-500 dark:text-ink-400">{label}</div>
      <div className="flex items-center gap-2">
        <code className="min-w-0 flex-1 truncate rounded-md bg-ink-100 px-2 py-1 font-mono text-xs text-ink-800 dark:bg-ink-850 dark:text-ink-100">
          {value}
        </code>
        <button
          type="button"
          onClick={async () => {
            await navigator.clipboard.writeText(value);
            setCopied(true);
            setTimeout(() => setCopied(false), 1500);
          }}
          className="rounded-md p-1.5 text-ink-500 hover:bg-ink-100 hover:text-ink-900 dark:hover:bg-ink-800 dark:hover:text-ink-50"
          aria-label={`Copy ${label.toLowerCase()}`}
        >
          {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
        </button>
      </div>
    </div>
  );
}

/** Shows a new token once, with what to do with it. */
export function NewToken({ hook, token }: { hook: WebhookSummary; token: WebhookToken }) {
  const url = `${location.origin}${hook.path}`;
  return (
    <div className="mt-3 space-y-3 rounded-lg border border-amber-500/30 bg-amber-500/6 p-4">
      <p className="text-sm text-ink-700 dark:text-ink-200">
        Copy the token now: it is not shown again.{' '}
        {token.applied
          ? 'The old token, if any, no longer works.'
          : `This webhook comes from ${hook.gitPath}: set tokenHash to the hash below there and commit; the token works after the next sync.`}
      </p>
      <CopyField label="Token" value={token.token} />
      {!token.applied && <CopyField label="Hash for tokenHash" value={token.hash} />}
      <CopyField label="Call it with" value={`curl -X POST -H 'Authorization: Bearer ${token.token}' -H 'Content-Type: application/json' -d '{}' ${url}`} />
    </div>
  );
}

function TokenButton({ hook, onToken }: { hook: WebhookSummary; onToken: (t: WebhookToken) => void }) {
  const qc = useQueryClient();
  const make = useMutation({
    mutationFn: () => api.webhookToken(hook.namespace, hook.name),
    onSuccess: (t) => {
      onToken(t);
      qc.invalidateQueries({ queryKey: ['webhooks'] });
      qc.invalidateQueries({ queryKey: ['runbook', hook.namespace, hook.runbook] });
    },
  });
  return (
    <>
      <button
        type="button"
        onClick={() => {
          if (!hook.hasToken || confirm('Make a new token? Callers using the current one will be refused.')) make.mutate();
        }}
        disabled={make.isPending}
        className="inline-flex items-center gap-1.5 rounded-lg border border-ink-200 px-2.5 py-1 text-xs font-medium whitespace-nowrap text-ink-700 hover:bg-ink-50 disabled:opacity-50 dark:border-ink-700 dark:text-ink-200 dark:hover:bg-ink-800"
      >
        <KeyRound className="size-3.5" aria-hidden />
        {hook.hasToken ? 'New token' : 'Make token'}
        <span className="sr-only"> for {hook.name}</span>
      </button>
      {make.error && (
        <div className="mt-2 text-left">
          <ErrorNote error={make.error} />
        </div>
      )}
    </>
  );
}

const small =
  'inline-flex items-center gap-1.5 rounded-lg border border-ink-200 px-2.5 py-1 text-xs font-medium whitespace-nowrap text-ink-700 hover:bg-ink-50 disabled:opacity-50 dark:border-ink-700 dark:text-ink-200 dark:hover:bg-ink-800';

/** Edit, and for webhooks not in Git, suspend and delete. */
function Manage({ hook }: { hook: WebhookSummary }) {
  const qc = useQueryClient();
  const done = () => {
    qc.invalidateQueries({ queryKey: ['webhooks'] });
    qc.invalidateQueries({ queryKey: ['runbook', hook.namespace, hook.runbook] });
  };
  const suspend = useMutation({ mutationFn: () => api.setWebhookSuspended(hook.namespace, hook.name, !hook.suspended), onSuccess: done });
  const remove = useMutation({ mutationFn: () => api.deleteWebhook(hook.namespace, hook.name), onSuccess: done });
  const error = suspend.error ?? remove.error;
  return (
    <>
      <Link to={`/webhooks/${hook.namespace}/${hook.name}/edit`} className={small}>
        <Pencil className="size-3.5" aria-hidden /> Edit<span className="sr-only"> {hook.name}</span>
      </Link>
      {!hook.gitPath && (
        <>
          <button type="button" className={small} disabled={suspend.isPending} onClick={() => suspend.mutate()}>
            {hook.suspended ? <Play className="size-3.5" aria-hidden /> : <Pause className="size-3.5" aria-hidden />}
            {hook.suspended ? 'Resume' : 'Suspend'}
            <span className="sr-only"> {hook.name}</span>
          </button>
          <button
            type="button"
            className={`${small} hover:border-rose-500/40 hover:text-rose-700 dark:hover:text-rose-400`}
            disabled={remove.isPending}
            onClick={() => {
              if (confirm(`Delete webhook ${hook.name}? Callers using it will get 401.`)) remove.mutate();
            }}
          >
            <Trash2 className="size-3.5" aria-hidden /> Delete<span className="sr-only"> {hook.name}</span>
          </button>
        </>
      )}
      {error && (
        <div className="mt-2 w-full text-left">
          <ErrorNote error={error} />
        </div>
      )}
    </>
  );
}

export function WebhookList({ hooks, showRunbook = true }: { hooks: WebhookSummary[]; showRunbook?: boolean }) {
  return (
    <ul className="divide-y divide-ink-100 rounded-xl border border-ink-200 bg-white dark:divide-ink-800 dark:border-ink-800 dark:bg-ink-900">
      {hooks.map((h) => (
        <WebhookRow key={`${h.namespace}/${h.name}`} h={h} showRunbook={showRunbook} />
      ))}
    </ul>
  );
}

function WebhookRow({ h, showRunbook }: { h: WebhookSummary; showRunbook: boolean }) {
  const [token, setToken] = useState<WebhookToken | null>(null);
  return (
        <li className={`px-5 py-4 ${h.suspended ? 'text-ink-400' : ''}`}>
          <div className="flex flex-wrap items-start gap-x-6 gap-y-2">
            <div className="min-w-0 flex-1">
              <div className="flex flex-wrap items-baseline gap-x-3 text-sm">
                <span className="font-medium text-ink-800 dark:text-ink-100">{h.name}</span>
                {showRunbook && (
                  <Link to={`/runbooks/${h.namespace}/${h.runbook}`} className="text-ink-600 hover:underline dark:text-ink-300">
                    runs {h.runbook}
                  </Link>
                )}
                {h.suspended && <span className="text-xs">suspended</span>}
                {!h.hasToken && <span className="text-xs text-amber-700 dark:text-amber-400">no token yet: calls are refused</span>}
              </div>
              <code className="mt-1 block truncate font-mono text-xs text-ink-500 dark:text-ink-400">POST {h.path}</code>
              {(h.forEach || h.params.length > 0) && (
                <div className="mt-1.5 flex flex-wrap gap-1.5 font-mono text-xs">
                  {h.forEach && <span className="rounded bg-signal-500/10 px-1.5 py-0.5 text-signal-700 dark:text-signal-400">for each {h.forEach}</span>}
                  {h.params.map((p) => (
                    <span key={p.name} className="rounded bg-ink-100 px-1.5 py-0.5 text-ink-700 dark:bg-ink-800 dark:text-ink-200">
                      {p.name}={p.value ?? p.from}
                    </span>
                  ))}
                </div>
              )}
              {h.message && <p className="mt-1 text-xs text-amber-700 dark:text-amber-400">{h.message}</p>}
            </div>
            <div className="text-xs whitespace-nowrap text-ink-500 dark:text-ink-400">
              {h.lastRunName ? (
                <Link to={`/runs/${h.namespace}/${h.lastRunName}`} className="hover:underline" title={absolute(h.lastCallTime)}>
                  called {relative(h.lastCallTime)}
                </Link>
              ) : h.lastCallTime ? (
                <span title={absolute(h.lastCallTime)}>called {relative(h.lastCallTime)}</span>
              ) : (
                'never called'
              )}
            </div>
            {h.canManage && (
              <div className="flex w-full flex-wrap gap-2 sm:w-auto">
                <TokenButton hook={h} onToken={setToken} />
                <Manage hook={h} />
              </div>
            )}
          </div>
          {token && <NewToken hook={h} token={token} />}
        </li>
  );
}
