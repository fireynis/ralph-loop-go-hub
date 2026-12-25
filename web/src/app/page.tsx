'use client';

import { useEffect, useState } from 'react';
import { useInstanceStore } from '@/store/instances';
import { InstanceCard } from '@/components/instance-card';
import type { AggregateStats } from '@/lib/types';

export default function OverviewPage() {
  const instances = useInstanceStore((s) => s.instances);
  const recentEvents = useInstanceStore((s) => s.recentEvents);
  const [stats, setStats] = useState<AggregateStats | null>(null);
  const [showFeed, setShowFeed] = useState(true);

  useEffect(() => {
    fetch('/api/v1/stats')
      .then((res) => (res.ok ? res.json() : null))
      .then((data: AggregateStats | null) => {
        if (data) setStats(data);
      })
      .catch(() => {});
  }, [recentEvents.length]);

  const allInstances = Array.from(instances.values());
  const active = allInstances.filter((i) => i.status === 'running');
  const stale = allInstances.filter((i) => i.status === 'stale');
  const inactive = allInstances.filter((i) => i.status !== 'running' && i.status !== 'stale');

  return (
    <div>
      <h1 className="text-2xl font-bold mb-6">Overview</h1>

      {stats && (
        <div className="mb-8 grid grid-cols-2 gap-4 sm:grid-cols-5">
          <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
            <p className="text-xs uppercase tracking-wide text-gray-500">Active</p>
            <p className="mt-1 text-2xl font-bold text-emerald-400">{stats.active_instances}</p>
          </div>
          <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
            <p className="text-xs uppercase tracking-wide text-gray-500">Sessions</p>
            <p className="mt-1 text-2xl font-bold text-white">{stats.total_sessions}</p>
          </div>
          <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
            <p className="text-xs uppercase tracking-wide text-gray-500">Iterations</p>
            <p className="mt-1 text-2xl font-bold text-white">{stats.total_iterations}</p>
          </div>
          <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
            <p className="text-xs uppercase tracking-wide text-gray-500">Tasks Closed</p>
            <p className="mt-1 text-2xl font-bold text-white">{stats.total_tasks_closed}</p>
          </div>
          <div className="rounded-lg border border-gray-700 bg-gray-800 p-4">
            <p className="text-xs uppercase tracking-wide text-gray-500">Pass Rate</p>
            <p className="mt-1 text-2xl font-bold text-white">
              {Math.round(stats.overall_pass_rate * 100)}%
            </p>
          </div>
        </div>
      )}

      {allInstances.length === 0 && (
        <div className="rounded-lg border border-gray-800 bg-gray-800/40 text-gray-400 text-center py-12 mb-8">
          No Ralph instances recorded yet. Start a Ralph loop with{' '}
          <code className="rounded bg-gray-900 px-1.5 py-0.5 text-gray-200">-hub-url</code>{' '}
          pointing here.
        </div>
      )}

      {active.length > 0 && (
        <section className="mb-8">
          <h2 className="text-lg font-semibold text-gray-300 mb-4">
            Active ({active.length})
          </h2>
          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
            {active.map((inst) => (
              <InstanceCard key={inst.instance_id} instance={inst} />
            ))}
          </div>
        </section>
      )}

      {stale.length > 0 && (
        <section className="mb-8">
          <h2 className="text-lg font-semibold text-amber-300 mb-4">
            Stale ({stale.length})
          </h2>
          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
            {stale.map((inst) => (
              <InstanceCard key={inst.instance_id} instance={inst} />
            ))}
          </div>
        </section>
      )}

      {inactive.length > 0 && (
        <section className="mb-8">
          <h2 className="text-lg font-semibold text-gray-400 mb-4">
            Recent / Ended ({inactive.length})
          </h2>
          <div className="grid grid-cols-1 md:grid-cols-2 lg:grid-cols-3 gap-4">
            {inactive.map((inst) => (
              <InstanceCard key={inst.instance_id} instance={inst} />
            ))}
          </div>
        </section>
      )}

      {recentEvents.length > 0 && (
        <section>
          <div className="mb-3 flex items-center justify-between">
            <h2 className="text-sm font-semibold uppercase tracking-wide text-gray-400">
              Live Activity ({recentEvents.length})
            </h2>
            <button
              onClick={() => setShowFeed((v) => !v)}
              className="text-xs text-gray-400 hover:text-gray-200"
            >
              {showFeed ? 'Hide' : 'Show'}
            </button>
          </div>
          {showFeed && (
            <div className="max-h-72 overflow-y-auto rounded-lg border border-gray-700 bg-gray-800 divide-y divide-gray-700">
              {recentEvents.slice(0, 25).map((ev) => (
                <div key={ev.event_id} className="flex items-center justify-between gap-4 px-4 py-2 text-xs">
                  <div className="flex items-center gap-2 min-w-0">
                    <span className="rounded bg-gray-700 px-2 py-0.5 font-mono text-gray-200">
                      {ev.type}
                    </span>
                    <span className="truncate text-gray-300">{ev.instance_id}</span>
                    {ev.data?.task_id && (
                      <span className="font-mono text-indigo-300">{ev.data.task_id}</span>
                    )}
                  </div>
                  <span className="whitespace-nowrap text-gray-500">
                    {new Date(ev.timestamp).toLocaleTimeString()}
                  </span>
                </div>
              ))}
            </div>
          )}
        </section>
      )}
    </div>
  );
}
