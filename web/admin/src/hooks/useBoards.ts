import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import { FAVORITES_ID, isStarred, listBoards, saveBoard, withStar, type Board, type BoardList, type StarType } from '@/api/boards'
import { errorMessage } from '@/lib/errors'

export const boardsKey = (hh: string) => ['boards', hh]

export function useBoards(hh: string | null | undefined) {
  return useQuery({ queryKey: boardsKey(hh ?? ''), queryFn: () => listBoards(hh!), enabled: !!hh, retry: false })
}

/** putBoardInCache replaces (or appends) one board in the cached list after a save. */
export function putBoardInCache(qc: QueryClient, hh: string, board: Board) {
  qc.setQueryData<BoardList>(boardsKey(hh), (old) => {
    if (!old) return old
    const has = old.boards.some((b) => b.id === board.id)
    return { ...old, boards: has ? old.boards.map((b) => (b.id === board.id ? board : b)) : [...old.boards, board] }
  })
}

/** useStar is the ★ for one device, routine or scene: it adds or removes a Favorites tile. */
export function useStar(hh: string, type: StarType, ref: string) {
  const qc = useQueryClient()
  const boards = useBoards(hh)
  const fav = boards.data?.boards.find((b) => b.id === FAVORITES_ID)
  const starred = isStarred(fav, type, ref)
  const m = useMutation({
    mutationFn: (on: boolean) => saveBoard(hh, FAVORITES_ID, { name: 'Favorites', visibility: 'private', tiles: withStar(fav?.tiles ?? [], type, ref, on) }),
    onSuccess: (b) => putBoardInCache(qc, hh, b),
    onError: (e) => toast.error(errorMessage(e, 'Could not update Favorites')),
  })
  return { starred, ready: !!boards.data, busy: m.isPending, toggle: () => m.mutate(!starred) }
}
