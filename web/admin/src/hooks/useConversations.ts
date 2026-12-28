import { useInfiniteQuery, useQuery } from '@tanstack/react-query'
import { getConversation, listConversations } from '@/api/conversations'

export const conversationsKey = (hh: string) => ['conversations', hh] as const

/** useConversations is the History list, newest first, older pages on demand. */
export function useConversations(hh: string) {
  return useInfiniteQuery({
    queryKey: conversationsKey(hh),
    queryFn: ({ pageParam }) => listConversations(hh, pageParam || undefined),
    initialPageParam: 0,
    getNextPageParam: (last) => last.next_before ?? undefined,
    enabled: !!hh,
    retry: false,
  })
}

/** useConversation is one past conversation, read-only. */
export function useConversation(hh: string, id: string) {
  return useQuery({
    queryKey: [...conversationsKey(hh), id],
    queryFn: () => getConversation(hh, id),
    enabled: !!hh && !!id,
    retry: false,
  })
}
