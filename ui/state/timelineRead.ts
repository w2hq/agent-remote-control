import { api } from '../api';
import { readOnlyBrowser } from '../browserMode';
import type { AgentTimeline } from '../types';
import { createStore } from './store';

type TimelineRead = { agent: string; id: string; conversation: boolean; after?: number; recent?: boolean };
const reads = new Map<string, Promise<AgentTimeline>>();
export const timelineGeneration = createStore(0);

export const timelineReadsPending = () => reads.size > 0;

export function resetTimelineReads() {
  reads.clear();
  timelineGeneration.set((old) => old + 1);
}

export function readTaskTimeline({ agent, id, conversation, after, recent }: TimelineRead): Promise<AgentTimeline> {
  const read = () =>
    conversation
      ? api<AgentTimeline>('agents/conversations/timeline', 'POST', {
          agent,
          id,
          ...(after === undefined ? {} : { after }),
          ...(recent ? { recent } : {}),
        })
      : api<AgentTimeline>(
          `agents/timeline/${encodeURIComponent(id)}${recent ? '?recent=1' : after === undefined ? '' : `?after=${after}`}`,
        );
  if (readOnlyBrowser) return read();
  const key = JSON.stringify([agent, id, conversation, after ?? null, recent === true]);
  const pending = reads.get(key);
  if (pending) return pending;
  const started = timelineGeneration.get();
  const request = read()
    .then((result) => {
      if (started !== timelineGeneration.get()) throw new Error('TIMELINE_SOURCE_CHANGED');
      return result;
    })
    .finally(() => {
      if (reads.get(key) === request) reads.delete(key);
    });
  reads.set(key, request);
  return request;
}
