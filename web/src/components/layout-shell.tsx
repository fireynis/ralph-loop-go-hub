'use client';

import { useWebSocket } from '@/hooks/useWebSocket';
import Link from 'next/link';
import { usePathname } from 'next/navigation';
import { useMemo } from 'react';

export function LayoutShell({ children }: { children: React.ReactNode }) {
  const pathname = usePathname();
  const wsUrl = useMemo(() => {
    if (typeof window === 'undefined') return '';
    return `${window.location.protocol === 'https:' ? 'wss:' : 'ws:'}//${window.location.host}/api/v1/ws`;
  }, []);

  const connState = useWebSocket(wsUrl);

  const badge =
    connState === 'connected'
      ? { dot: 'bg-emerald-400', text: 'text-emerald-300', label: 'Live' }
      : connState === 'reconnecting'
        ? { dot: 'bg-amber-400 animate-pulse', text: 'text-amber-300', label: 'Reconnecting' }
        : { dot: 'bg-gray-500', text: 'text-gray-400', label: 'Offline' };

  const navClass = (active: boolean) =>
    active ? 'text-white font-medium' : 'text-gray-400 hover:text-white transition-colors';

  return (
    <div className="min-h-screen bg-gray-900 text-gray-100">
      <nav className="border-b border-gray-800 px-6 py-4">
        <div className="mx-auto flex max-w-7xl items-center justify-between gap-4">
          <div className="flex items-center gap-6">
            <Link href="/" className="text-xl font-bold text-white">
              Ralph Hub
            </Link>
            <Link href="/" className={navClass(pathname === '/')}>
              Overview
            </Link>
            <Link href="/sessions" className={navClass(pathname.startsWith('/sessions'))}>
              Sessions
            </Link>
            <Link href="/settings" className={navClass(pathname.startsWith('/settings'))}>
              Settings
            </Link>
          </div>
          <span
            className={`inline-flex items-center gap-1.5 rounded-full border border-gray-700 bg-gray-800 px-2.5 py-0.5 text-xs ${badge.text}`}
          >
            <span className={`inline-block h-1.5 w-1.5 rounded-full ${badge.dot}`} />
            {badge.label}
          </span>
        </div>
      </nav>
      <main className="mx-auto max-w-7xl p-6">{children}</main>
    </div>
  );
}
