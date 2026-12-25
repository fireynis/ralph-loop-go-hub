'use client';

import { useEffect, useRef, useState } from 'react';
import { useInstanceStore } from '@/store/instances';
import type { RalphEvent, InstanceState } from '@/lib/types';

export type ConnectionState = 'connected' | 'reconnecting' | 'offline';

export function useWebSocket(url: string): ConnectionState {
  const wsRef = useRef<WebSocket | null>(null);
  const reconnectTimerRef = useRef<ReturnType<typeof setTimeout> | null>(null);
  const backoffRef = useRef(1000);
  const unmountedRef = useRef(false);
  const [connState, setConnState] = useState<ConnectionState>('offline');

  useEffect(() => {
    if (!url) return;
    unmountedRef.current = false;

    const fetchInitial = async () => {
      try {
        const res = await fetch('/api/v1/instances?include_inactive=true');
        if (res.ok) {
          const instances: InstanceState[] = await res.json();
          useInstanceStore.getState().setInstances(instances);
        }
      } catch {
        // Keep trying on WS open / reconnect
      }
    };

    // Always fetch initial state independently of WebSocket connectivity.
    fetchInitial();

    function connect() {
      if (unmountedRef.current) return;

      const ws = new WebSocket(url);
      wsRef.current = ws;

      ws.onopen = async () => {
        backoffRef.current = 1000;
        setConnState('connected');
        await fetchInitial();
      };

      ws.onmessage = (msg) => {
        try {
          const payload = JSON.parse(msg.data);
          if (payload.type === 'instance.stale' && payload.instance_id) {
            useInstanceStore.getState().markStale(payload.instance_id);
            return;
          }
          if (payload.type === 'command.queued') {
            return;
          }
          useInstanceStore.getState().handleEvent(payload as RalphEvent);
        } catch {
          // Ignore malformed messages
        }
      };

      ws.onclose = () => {
        if (unmountedRef.current) return;
        setConnState('reconnecting');
        scheduleReconnect();
      };

      ws.onerror = () => {
        ws.close();
      };
    }

    function scheduleReconnect() {
      if (unmountedRef.current) return;
      const delay = backoffRef.current;
      backoffRef.current = Math.min(delay * 2, 30000);
      reconnectTimerRef.current = setTimeout(() => {
        reconnectTimerRef.current = null;
        connect();
      }, delay);
    }

    connect();

    return () => {
      unmountedRef.current = true;
      if (reconnectTimerRef.current !== null) {
        clearTimeout(reconnectTimerRef.current);
        reconnectTimerRef.current = null;
      }
      if (wsRef.current) {
        wsRef.current.close();
        wsRef.current = null;
      }
    };
  }, [url]);

  return connState;
}
