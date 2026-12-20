import { ArrowDown, Copy, Check, RotateCw } from 'lucide-react';
import { useEffect, useLayoutEffect, useRef, useState } from 'react';

const MAX_LINES = 10_000;

type State = 'connecting' | 'streaming' | 'ended' | 'gone' | 'lost';

/** Follows a run's logs over server-sent events. */
export function useLogStream(url: string, attempt: number) {
  const [lines, setLines] = useState<string[]>([]);
  const [state, setState] = useState<State>('connecting');
  const [note, setNote] = useState('');

  useEffect(() => {
    setLines([]);
    setState('connecting');
    setNote('');
    const es = new EventSource(url);
    let buffer: string[] = [];
    let frame = 0;
    const flush = () => {
      frame = 0;
      const batch = buffer;
      buffer = [];
      setLines((prev) => {
        const next = prev.concat(batch);
        return next.length > MAX_LINES ? next.slice(next.length - MAX_LINES) : next;
      });
    };
    es.addEventListener('open', () => setState('streaming'));
    es.addEventListener('line', (e) => {
      buffer.push(JSON.parse((e as MessageEvent<string>).data) as string);
      // batch bursts of lines into one render
      if (!frame) frame = requestAnimationFrame(flush);
    });
    es.addEventListener('end', () => {
      es.close();
      flush();
      setState('ended');
    });
    es.addEventListener('gone', (e) => {
      es.close();
      flush();
      setNote(JSON.parse((e as MessageEvent<string>).data) as string);
      setState('gone');
    });
    es.addEventListener('error', () => {
      // EventSource would reconnect and replay from the start; stop instead
      if (es.readyState !== EventSource.CLOSED) es.close();
      setState((s) => (s === 'ended' || s === 'gone' ? s : 'lost'));
    });
    return () => {
      es.close();
      if (frame) cancelAnimationFrame(frame);
    };
  }, [url, attempt]);

  return { lines, state, note };
}

export function LogView({ url, live }: { url: string; live: boolean }) {
  const [attempt, setAttempt] = useState(0);
  const { lines, state, note } = useLogStream(url, attempt);
  const box = useRef<HTMLDivElement>(null);
  const [follow, setFollow] = useState(true);
  const [copied, setCopied] = useState(false);

  useLayoutEffect(() => {
    if (follow && box.current) box.current.scrollTop = box.current.scrollHeight;
  }, [lines, follow]);

  const onScroll = () => {
    const el = box.current;
    if (el) setFollow(el.scrollHeight - el.scrollTop - el.clientHeight < 24);
  };

  const copy = async () => {
    await navigator.clipboard.writeText(lines.join('\n'));
    setCopied(true);
    setTimeout(() => setCopied(false), 1500);
  };

  const status =
    state === 'connecting'
      ? 'Waiting for the pod…'
      : state === 'streaming'
        ? live
          ? 'Following'
          : 'Loading'
        : state === 'ended'
          ? `${lines.length} ${lines.length === 1 ? 'line' : 'lines'}`
          : state === 'gone'
            ? note
            : 'Connection lost';

  const btn =
    'inline-flex items-center gap-1.5 rounded-md px-2 py-1 text-xs text-ink-400 hover:bg-ink-800 hover:text-ink-100';

  return (
    <div className="overflow-hidden rounded-xl bg-ink-900 ring-1 ring-ink-900 dark:bg-ink-950 dark:ring-ink-800">
      <div className="flex items-center gap-3 border-b border-ink-800 px-4 py-2">
        <span className="flex items-center gap-2 text-xs text-ink-400" aria-live="polite">
          {state === 'streaming' && live && (
            <span className="size-1.5 animate-pulse rounded-full bg-signal-400 motion-reduce:animate-none" aria-hidden />
          )}
          {status}
        </span>
        <span className="ml-auto flex items-center gap-1">
          {state === 'lost' && (
            <button type="button" className={btn} onClick={() => setAttempt((a) => a + 1)}>
              <RotateCw className="size-3.5" aria-hidden /> Reconnect
            </button>
          )}
          {lines.length > 0 && (
            <button type="button" className={btn} onClick={copy}>
              {copied ? <Check className="size-3.5" aria-hidden /> : <Copy className="size-3.5" aria-hidden />}
              {copied ? 'Copied' : 'Copy'}
            </button>
          )}
        </span>
      </div>
      <div className="relative">
        <div
          ref={box}
          onScroll={onScroll}
          className="max-h-[28rem] min-h-32 overflow-auto py-3 font-mono text-[13px] leading-6 text-ink-100"
          role="log"
          aria-label="Run output"
          tabIndex={0}
        >
          {lines.length === 0 && state !== 'connecting' && state !== 'streaming' ? (
            <p className="px-4 text-ink-500">{state === 'ended' ? 'This run printed nothing.' : ''}</p>
          ) : (
            <table className="w-full border-collapse">
              <tbody>
                {lines.map((l, i) => (
                  <tr key={i} className="hover:bg-white/[0.03]">
                    <td className="w-12 pr-4 pl-4 text-right align-top text-ink-600 select-none tabular-nums">{i + 1}</td>
                    <td
                      className={`pr-4 break-all whitespace-pre-wrap ${
                        l.startsWith('── ') && l.endsWith(' ──') ? 'pt-2 font-semibold text-signal-400' : ''
                      }`}
                    >
                      {l || '\u00a0'}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </div>
        {!follow && (
          <button
            type="button"
            onClick={() => setFollow(true)}
            className="absolute right-4 bottom-4 inline-flex items-center gap-1.5 rounded-full bg-ink-700 px-3 py-1.5 text-xs text-ink-50 shadow-lg hover:bg-ink-600"
          >
            <ArrowDown className="size-3.5" aria-hidden /> Jump to latest
          </button>
        )}
      </div>
    </div>
  );
}
