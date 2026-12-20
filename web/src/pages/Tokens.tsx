import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Copy, Plus, Trash2 } from 'lucide-react';
import { useState, type FormEvent } from 'react';
import { api } from '../api';
import { absolute, relative } from '../format';
import { Button, Empty, ErrorNote, Loading, PageHeader } from '../components/ui';

export function Tokens() {
  const qc = useQueryClient();
  const list = useQuery({ queryKey: ['tokens'], queryFn: api.tokens });
  const [name, setName] = useState('');
  const [made, setMade] = useState<string | null>(null);
  const [copied, setCopied] = useState(false);
  const create = useMutation({
    mutationFn: () => api.createToken(name.trim()),
    onSuccess: (t) => {
      setMade(t.token);
      setName('');
      qc.invalidateQueries({ queryKey: ['tokens'] });
    },
  });
  const remove = useMutation({
    mutationFn: api.deleteToken,
    onSuccess: () => qc.invalidateQueries({ queryKey: ['tokens'] }),
  });

  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (name.trim()) create.mutate();
  };

  return (
    <>
      <PageHeader title="API tokens" />
      <p className="-mt-5 mb-8 max-w-2xl text-ink-600 dark:text-ink-300">
        A token acts as you, with your role, for scripts and pipelines: send it as{' '}
        <code className="font-mono text-sm">Authorization: Bearer &lt;token&gt;</code> to the same API the UI uses. A token
        cannot make or delete tokens.
      </p>

      <form onSubmit={submit} className="mb-6 flex max-w-xl gap-2">
        <label htmlFor="token-name" className="sr-only">
          Token name
        </label>
        <input
          id="token-name"
          value={name}
          onChange={(e) => setName(e.target.value)}
          placeholder="What uses it, such as github-actions"
          maxLength={64}
          className="block w-full rounded-lg border border-ink-200 bg-white px-3 py-2 text-sm text-ink-900 placeholder:text-ink-400 focus:border-signal-500 focus:outline-none dark:border-ink-700 dark:bg-ink-950 dark:text-ink-50"
        />
        <Button variant="primary" type="submit" disabled={create.isPending || !name.trim()}>
          <Plus className="size-4" aria-hidden /> Make token
        </Button>
      </form>
      {create.error && (
        <div className="mb-6 max-w-xl">
          <ErrorNote error={create.error} />
        </div>
      )}
      {made && (
        <div className="mb-6 max-w-xl rounded-lg border border-amber-500/30 bg-amber-500/6 p-4" role="status">
          <p className="mb-2 text-sm text-ink-700 dark:text-ink-200">Copy it now: it is not shown again.</p>
          <div className="flex items-center gap-2">
            <code className="min-w-0 flex-1 truncate rounded-md bg-ink-100 px-2 py-1 font-mono text-xs text-ink-800 dark:bg-ink-850 dark:text-ink-100">
              {made}
            </code>
            <button
              type="button"
              onClick={async () => {
                await navigator.clipboard.writeText(made);
                setCopied(true);
                setTimeout(() => setCopied(false), 1500);
              }}
              className="rounded-md p-1.5 text-ink-500 hover:bg-ink-100 hover:text-ink-900 dark:hover:bg-ink-800 dark:hover:text-ink-50"
              aria-label="Copy token"
            >
              {copied ? <Check className="size-3.5" /> : <Copy className="size-3.5" />}
            </button>
          </div>
        </div>
      )}

      {list.isPending && <Loading />}
      {list.error && <ErrorNote error={list.error} />}
      {remove.error && <ErrorNote error={remove.error} />}
      {list.data?.length === 0 && <Empty title="No tokens">Make one above for a script or pipeline.</Empty>}
      {list.data && list.data.length > 0 && (
        <ul className="max-w-xl divide-y divide-ink-100 rounded-xl border border-ink-200 bg-white dark:divide-ink-800 dark:border-ink-800 dark:bg-ink-900">
          {list.data.map((t) => (
            <li key={t.id} className="flex items-center gap-4 px-5 py-3 text-sm">
              <div className="min-w-0 flex-1">
                <div className="truncate font-medium text-ink-800 dark:text-ink-100">{t.name}</div>
                <div className="text-xs text-ink-500 dark:text-ink-400">
                  <span className="font-mono">tft_{t.id}_…</span> · made <span title={absolute(t.createdAt)}>{relative(t.createdAt)}</span> ·{' '}
                  {t.lastUsed ? <span title={absolute(t.lastUsed)}>used {relative(t.lastUsed)}</span> : 'never used'}
                </div>
              </div>
              <button
                type="button"
                onClick={() => {
                  if (confirm(`Delete the token ${t.name}? Whatever uses it stops working.`)) remove.mutate(t.id);
                }}
                className="rounded-md p-1.5 text-ink-400 hover:bg-rose-500/10 hover:text-rose-600"
                aria-label={`Delete token ${t.name}`}
              >
                <Trash2 className="size-4" />
              </button>
            </li>
          ))}
        </ul>
      )}
    </>
  );
}
