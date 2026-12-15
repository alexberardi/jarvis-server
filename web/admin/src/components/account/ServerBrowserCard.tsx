import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { getServerBrowser, setServerBrowser, type ServerBrowser } from '@/api/serverBrowser'
import { Card, Switch, toast } from '@/components/ui'
import { useAuth } from '@/hooks/useAuth'
import { errorMessage } from '@/lib/errors'

/**
 * ServerBrowserCard lets a member keep their errands off Jarvis's own browser (ALWAYS-ON.md G5,
 * decision 6). Shown only once a household admin has turned the browser on.
 */
export default function ServerBrowserCard() {
  const { activeHouseholdId: hh } = useAuth()
  const qc = useQueryClient()
  const key = ['server-browser', hh] as const
  const q = useQuery({ queryKey: key, queryFn: () => getServerBrowser(hh), enabled: !!hh })
  const set = useMutation({
    mutationFn: (use: boolean) => setServerBrowser(hh, use),
    onSuccess: (use) => {
      qc.setQueryData<ServerBrowser>(key, (d) => (d ? { ...d, use } : d))
      toast.success(use ? 'Your errands can use it' : 'Your errands use only your computers')
    },
    onError: (err) => toast.error(errorMessage(err, "Couldn't change it. Try again.")),
  })

  if (!q.data?.household_on) return null
  return (
    <Card as="section" aria-labelledby="account-server-browser">
      <h2 id="account-server-browser" className="text-subheading text-text">
        Jarvis’s own browser
      </h2>
      <p className="mt-1 text-small text-pretty text-text-muted">
        When none of your computers can do an errand on a website, Jarvis browses on the server instead, in a browser kept just for you.
      </p>
      <Switch
        id="server-browser-use"
        className="mt-4"
        label="Use it for my errands"
        description="Off, errands that need a website run only on your computers. This applies in every household."
        checked={q.data.use}
        disabled={set.isPending}
        onCheckedChange={(use) => set.mutate(use)}
      />
    </Card>
  )
}
