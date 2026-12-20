import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Check, X } from 'lucide-react';
import { useId, useState } from 'react';
import { api } from '../api';
import { Button, ErrorNote } from './ui';

/** Approve or reject a run, with a comment that rejecting requires. */
export function Decide({ ns, name, compact = false }: { ns: string; name: string; compact?: boolean }) {
  const qc = useQueryClient();
  const id = useId();
  const [comment, setComment] = useState('');
  const [needComment, setNeedComment] = useState(false);
  const decide = useMutation({
    mutationFn: (approved: boolean) => (approved ? api.approve : api.reject)(ns, name, comment.trim()),
    onSuccess: () => {
      setComment('');
      qc.invalidateQueries({ queryKey: ['approvals'] });
      qc.invalidateQueries({ queryKey: ['run', ns, name] });
      qc.invalidateQueries({ queryKey: ['runs'] });
    },
  });

  const reject = () => {
    if (!comment.trim()) {
      setNeedComment(true);
      document.getElementById(id)?.focus();
      return;
    }
    decide.mutate(false);
  };

  return (
    <div className="space-y-3">
      <div>
        <label htmlFor={id} className={compact ? 'sr-only' : 'mb-1.5 block text-sm font-medium text-ink-700 dark:text-ink-200'}>
          Comment
        </label>
        <textarea
          id={id}
          rows={compact ? 1 : 2}
          maxLength={1000}
          value={comment}
          onChange={(e) => {
            setComment(e.target.value);
            if (e.target.value.trim()) setNeedComment(false);
          }}
          placeholder={compact ? 'Comment (needed to reject)' : 'Optional when approving, needed when rejecting'}
          aria-invalid={needComment}
          aria-describedby={needComment ? `${id}-err` : undefined}
          className={`block w-full resize-y rounded-lg border bg-white px-3 py-2 text-sm text-ink-900 placeholder:text-ink-400 focus:outline-none dark:bg-ink-950 dark:text-ink-50 ${
            needComment
              ? 'border-rose-400 focus:ring-2 focus:ring-rose-500/30'
              : 'border-ink-200 focus:border-signal-500 focus:ring-2 focus:ring-signal-500/20 dark:border-ink-700'
          }`}
        />
        {needComment && (
          <p id={`${id}-err`} className="mt-1 text-xs text-rose-600 dark:text-rose-400">
            Say why you are rejecting it.
          </p>
        )}
      </div>
      <div className="flex gap-2">
        <Button variant="primary" onClick={() => decide.mutate(true)} disabled={decide.isPending}>
          <Check className="size-4" aria-hidden /> Approve
        </Button>
        <Button onClick={reject} disabled={decide.isPending}>
          <X className="size-4" aria-hidden /> Reject
        </Button>
      </div>
      {decide.error && <ErrorNote error={decide.error} />}
    </div>
  );
}
