import { useInfiniteQuery } from '@tanstack/react-query'
import { getThread } from '@/api/thread'

const PAGE = 50

export const threadKey = (hh: string) => ['thread', hh] as const

/** useThreadHistory is the member's stored thread, newest page first fetched, older on demand. */
export function useThreadHistory(hh: string) {
  return useInfiniteQuery({
    queryKey: threadKey(hh),
    queryFn: ({ pageParam }) => getThread(hh, pageParam || undefined, PAGE),
    initialPageParam: 0,
    // An older page exists while the last one fetched was full.
    getNextPageParam: (last) => (last.messages.length === PAGE ? last.messages[0].id : undefined),
    enabled: !!hh,
    // A snapshot: the open conversation's own turns are shown live below it, not refetched.
    staleTime: Infinity,
    refetchOnWindowFocus: false,
    retry: false,
  })
}
