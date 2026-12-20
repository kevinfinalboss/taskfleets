import { useQuery } from '@tanstack/react-query';
import { Play, RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useState, type FormEvent } from 'react';
import { api } from '../api';
import type { Param } from '../types';
import { Button, ErrorNote } from './ui';

function useCallbackSet(setValues: (f: (s: Record<string, string>) => Record<string, string>) => void) {
  return useCallback((name: string, v: string) => setValues((s) => (s[name] === v ? s : { ...s, [name]: v })), [setValues]);
}

function initial(params: Param[], values?: Record<string, string>): Record<string, string> {
  return Object.fromEntries(params.map((p) => [p.name, values?.[p.name] ?? p.default ?? (p.type === 'boolean' ? 'false' : '')]));
}

/** Mirrors internal/params so most mistakes show up before the request. */
export function problem(p: Param, v: string): string | null {
  if (v === '') return p.required ? 'Required' : null;
  switch (p.type ?? 'string') {
    case 'number':
      return Number.isFinite(Number(v)) ? null : 'Enter a number';
    case 'choice':
      // listed from the cluster: the select offers only those, and the server checks again
      if (p.choicesFrom) return null;
      return p.choices?.includes(v) ? null : `Choose one of ${p.choices?.join(', ')}`;
    case 'string':
      if (p.pattern) {
        try {
          // Go's RE2 and JS regexes agree on the patterns people write here
          if (!new RegExp(p.pattern).test(v)) return `Must match ${p.pattern}`;
        } catch {
          return null;
        }
      }
      return null;
    default:
      return null;
  }
}

/** The params whose values a param's choices depend on, from $(params.x). */
function dependsOn(p: Param): string[] {
  const ns = p.choicesFrom?.kubernetes.namespace ?? '';
  return [...ns.matchAll(/\$\(params\.([a-z][a-z0-9-]*)\)/g)].map((m) => m[1] ?? '');
}

/** A select whose options come from the cluster, as the runbook's service account sees it. */
function DynamicChoice({
  runbook,
  p,
  values,
  value,
  onChange,
  className,
  ...aria
}: {
  runbook: { namespace: string; name: string };
  p: Param;
  values: Record<string, string>;
  value: string;
  onChange: (v: string) => void;
  className: string;
  id: string;
  'aria-invalid': boolean;
  'aria-describedby'?: string;
}) {
  const deps = Object.fromEntries(dependsOn(p).map((d) => [d, values[d] ?? '']));
  const choices = useQuery({
    queryKey: ['choices', runbook.namespace, runbook.name, p.name, deps],
    queryFn: () => api.choices(runbook.namespace, runbook.name, p.name, deps),
    staleTime: 10_000,
  });
  const list = choices.data?.choices;
  useEffect(() => {
    // a value from before a param it depends on changed
    if (list && value && !list.includes(value)) onChange('');
  }, [list, value, onChange]);
  const waiting = choices.data?.waiting;
  return (
    <>
      <div className="flex gap-2">
        <select
          {...aria}
          value={value}
          onChange={(e) => onChange(e.target.value)}
          disabled={!list || !!waiting}
          className={`${className} disabled:opacity-60`}
        >
          <option value="">
            {choices.isPending ? 'Loading…' : waiting ? `Choose ${waiting} first` : list?.length === 0 ? 'Nothing to choose' : 'Choose…'}
          </option>
          {list?.map((c) => (
            <option key={c} value={c}>
              {c}
            </option>
          ))}
        </select>
        <button
          type="button"
          onClick={() => choices.refetch()}
          className="rounded-lg border border-ink-200 px-2.5 text-ink-500 hover:bg-ink-50 hover:text-ink-900 dark:border-ink-700 dark:hover:bg-ink-800 dark:hover:text-ink-50"
          aria-label={`Reload the choices of ${p.name}`}
          title="Reload the choices"
        >
          <RefreshCw className={`size-3.5 ${choices.isFetching ? 'animate-spin' : ''}`} aria-hidden />
        </button>
      </div>
      {choices.error && <p className="mt-1 text-xs text-rose-600 dark:text-rose-400">Could not list the choices: {(choices.error as Error).message}</p>}
    </>
  );
}

const field =
  'block w-full rounded-lg border bg-white px-3 py-2 text-sm text-ink-900 placeholder:text-ink-400 focus:outline-none dark:bg-ink-950 dark:text-ink-50';

export function ParamForm({
  runbook,
  params,
  onSubmit,
  pending,
  error,
}: {
  runbook: { namespace: string; name: string };
  params: Param[];
  /** values are plain params; secrets go to a Secret, never into the run. */
  onSubmit: (values: Record<string, string>, secrets: Record<string, string>) => void;
  pending: boolean;
  error: unknown;
}) {
  const [values, setValues] = useState(() => initial(params));
  const [touched, setTouched] = useState(false);
  const problems = Object.fromEntries(params.map((p) => [p.name, problem(p, values[p.name] ?? '')]));
  const valid = Object.values(problems).every((x) => x === null);

  const submit = (e: FormEvent) => {
    e.preventDefault();
    setTouched(true);
    if (!valid) return;
    // send only what was filled in: the server applies the defaults
    const secret = new Set(params.filter((p) => p.type === 'secret').map((p) => p.name));
    const filled = Object.entries(values).filter(([, v]) => v !== '');
    onSubmit(
      Object.fromEntries(filled.filter(([k]) => !secret.has(k))),
      Object.fromEntries(filled.filter(([k]) => secret.has(k))),
    );
  };

  const set = useCallbackSet(setValues);

  return (
    <form onSubmit={submit} noValidate className="space-y-5">
      {params.length === 0 && <p className="text-sm text-ink-500 dark:text-ink-400">This runbook takes no parameters.</p>}
      {params.map((p) => {
        const id = `param-${p.name}`;
        const err = touched ? problems[p.name] : null;
        const border = err
          ? 'border-rose-500 focus:border-rose-500'
          : 'border-ink-200 focus:border-signal-500 dark:border-ink-700';
        const hint =
          p.description ||
          (p.type === 'secret' ? 'Hidden in the logs and kept out of the run; not saved for reruns.' : p.pattern ? `Matches ${p.pattern}` : '');
        const describedBy = [hint && `${id}-hint`, err && `${id}-err`].filter(Boolean).join(' ') || undefined;
        return (
          <div key={p.name}>
            {p.type === 'boolean' ? (
              <label className="flex items-center gap-2.5 text-sm font-medium text-ink-800 dark:text-ink-100">
                <input
                  id={id}
                  type="checkbox"
                  checked={values[p.name] === 'true'}
                  onChange={(e) => set(p.name, e.target.checked ? 'true' : 'false')}
                  className="size-4 rounded border-ink-300 accent-signal-600"
                  aria-describedby={describedBy}
                />
                <span className="font-mono">{p.name}</span>
              </label>
            ) : (
              <>
                <label htmlFor={id} className="mb-1.5 flex items-baseline gap-2 text-sm font-medium text-ink-800 dark:text-ink-100">
                  <span className="font-mono">{p.name}</span>
                  {p.type === 'secret' && <span className="text-xs font-normal text-amber-600 dark:text-amber-400">secret</span>}
                  {p.required && <span className="text-xs font-normal text-ink-400">required</span>}
                </label>
                {p.type === 'choice' && p.choicesFrom ? (
                  <DynamicChoice
                    runbook={runbook}
                    p={p}
                    values={values}
                    value={values[p.name] ?? ''}
                    onChange={(v) => set(p.name, v)}
                    className={`${field} ${border}`}
                    id={id}
                    aria-invalid={!!err}
                    aria-describedby={describedBy}
                  />
                ) : p.type === 'choice' ? (
                  <select
                    id={id}
                    value={values[p.name]}
                    onChange={(e) => set(p.name, e.target.value)}
                    className={`${field} ${border}`}
                    aria-invalid={!!err}
                    aria-describedby={describedBy}
                  >
                    {!p.default && <option value="">Choose…</option>}
                    {p.choices?.map((c) => (
                      <option key={c} value={c}>
                        {c}
                      </option>
                    ))}
                  </select>
                ) : (
                  <input
                    id={id}
                    type={p.type === 'secret' ? 'password' : 'text'}
                    inputMode={p.type === 'number' ? 'decimal' : undefined}
                    value={values[p.name]}
                    onChange={(e) => set(p.name, e.target.value)}
                    placeholder={p.default}
                    className={`${field} ${border}`}
                    aria-invalid={!!err}
                    aria-describedby={describedBy}
                    autoComplete={p.type === 'secret' ? 'new-password' : 'off'}
                    spellCheck={false}
                  />
                )}
              </>
            )}
            {hint && (
              <p id={`${id}-hint`} className="mt-1.5 text-xs text-ink-500 dark:text-ink-400">
                {hint}
              </p>
            )}
            {err && (
              <p id={`${id}-err`} className="mt-1 text-xs font-medium text-rose-600 dark:text-rose-400">
                {err}
              </p>
            )}
          </div>
        );
      })}
      {error != null && <ErrorNote error={error} />}
      <Button variant="primary" type="submit" disabled={pending} className="w-full sm:w-auto">
        <Play className="size-4" aria-hidden />
        {pending ? 'Starting…' : 'Run'}
      </Button>
    </form>
  );
}
