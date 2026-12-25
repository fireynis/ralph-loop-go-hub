'use client';

import Link from 'next/link';
import type { InstanceState } from '@/lib/types';
import { useState, useEffect } from 'react';

interface InstanceCardProps {
  instance: InstanceState;
}

function formatRelativeTime(timestamp: string): string {
  const now = Date.now();
  const then = new Date(timestamp).getTime();
  const diffMs = now - then;

  if (diffMs < 0) return 'just now';

  const seconds = Math.floor(diffMs / 1000);
  if (seconds < 60) return `${seconds}s ago`;

  const minutes = Math.floor(seconds / 60);
  if (minutes < 60) return `${minutes}m ago`;

  const hours = Math.floor(minutes / 60);
  if (hours < 24) return `${hours}h ago`;

  const days = Math.floor(hours / 24);
  return `${days}d ago`;
}

function useRelativeTime(timestamp: string): string {
  const [text, setText] = useState(() => formatRelativeTime(timestamp));

  useEffect(() => {
    const update = () => setText(formatRelativeTime(timestamp));
    update();
    const age = Date.now() - new Date(timestamp).getTime();
    const interval = age < 60_000 ? 1_000 : age < 3_600_000 ? 30_000 : 60_000;
    const id = setInterval(update, interval);
    return () => clearInterval(id);
  }, [timestamp]);

  return text;
}

function getPassRate(instance: InstanceState): number | null {
  const analytics = instance.context?.analytics;
  if (!analytics) return null;
  const total = analytics.passed_count + analytics.failed_count;
  if (total === 0) return null;
  return analytics.passed_count / total;
}

function getBorderColor(instance: InstanceState): string {
  if (instance.status === 'ended') return 'border-l-gray-500';
  if (instance.status === 'stale') return 'border-l-amber-500';
  if (instance.status === 'running') {
    const passRate = getPassRate(instance);
    if (passRate !== null && passRate < 0.7) return 'border-l-amber-500';
    return 'border-l-emerald-500';
  }
  return 'border-l-gray-500';
}

function trackerBadgeClass(tracker: string): string {
  switch (tracker) {
    case 'linear':
      return 'bg-indigo-500/20 text-indigo-300';
    case 'beads':
    case 'beads-legacy':
      return 'bg-emerald-500/20 text-emerald-300';
    case 'local':
      return 'bg-sky-500/20 text-sky-300';
    default:
      return 'bg-gray-700 text-gray-300';
  }
}

export function InstanceCard({ instance }: InstanceCardProps) {
  const passRate = getPassRate(instance);
  const borderColor = getBorderColor(instance);
  const context = instance.context;
  const lastEventAgo = useRelativeTime(instance.last_event);
  const scopeLabel = instance.scope || instance.epic;

  return (
    <Link href={`/instances/${encodeURIComponent(instance.instance_id)}`}>
      <div
        className={`rounded-lg bg-gray-800 border-l-4 ${borderColor} p-4 hover:bg-gray-700/70 transition-colors cursor-pointer`}
      >
        <div className="flex items-start justify-between gap-2 mb-2">
          <h3 className="text-lg font-bold text-gray-100 truncate">
            {instance.repo}
          </h3>
          <span className="text-xs text-gray-500 whitespace-nowrap">
            {lastEventAgo}
          </span>
        </div>

        <div className="mb-3 flex flex-wrap items-center gap-2">
          {scopeLabel && (
            <p className="text-sm text-gray-400 truncate">{scopeLabel}</p>
          )}
          {instance.tracker && (
            <span className={`rounded px-1.5 py-0.5 text-[11px] font-medium uppercase ${trackerBadgeClass(instance.tracker)}`}>
              {instance.tracker}
            </span>
          )}
          {instance.status === 'stale' && (
            <span className="rounded bg-amber-500/20 px-1.5 py-0.5 text-[11px] font-medium text-amber-300">
              stale
            </span>
          )}
        </div>

        <div className="grid grid-cols-2 gap-2 text-sm">
          {context?.current_phase && (
            <div>
              <span className="text-gray-500">Phase</span>
              <p className="text-gray-300 font-medium">{context.current_phase}</p>
            </div>
          )}

          {context && (
            <div>
              <span className="text-gray-500">Iteration</span>
              <p className="text-gray-300 font-medium">
                {context.current_iteration} / {context.max_iterations}
              </p>
            </div>
          )}

          {passRate !== null && (
            <div>
              <span className="text-gray-500">Pass Rate</span>
              <p className={`font-medium ${passRate >= 0.7 ? 'text-emerald-400' : 'text-amber-400'}`}>
                {Math.round(passRate * 100)}%
              </p>
            </div>
          )}

          {context?.analytics && (
            <div>
              <span className="text-gray-500">Tasks Closed</span>
              <p className="text-gray-300 font-medium">
                {context.analytics.tasks_closed}
              </p>
            </div>
          )}
        </div>
      </div>
    </Link>
  );
}
