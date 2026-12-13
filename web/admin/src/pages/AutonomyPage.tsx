import { useState } from "react";
import { Link } from "react-router-dom";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { History, ShieldCheck, Trash2 } from "lucide-react";
import {
  deleteAutonomyRule,
  getAutonomy,
  getAutonomyActivity,
  listMembers,
  putAutonomyRule,
  type AutonomyEvent,
  type AutonomyRule,
} from "@/api/household";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  EmptyState,
  ErrorState,
  Input,
  List,
  PageHeader,
  Select,
  SkeletonList,
  toast,
  type BadgeTone,
} from "@/components/ui";
import { useAuth } from "@/hooks/useAuth";
import { errorMessage } from "@/lib/errors";
import { formatServerTime } from "@/lib/time";
import type { ReactNode } from "react";

/** Row is a list row whose second line wraps: a rule's note or an action's reason is the point. */
function Row({
  title,
  description,
  trailing,
}: {
  title: ReactNode;
  description?: string;
  trailing: ReactNode;
}) {
  return (
    <li className="flex min-h-11 items-start gap-3 px-4 py-2.5 md:px-5">
      <span className="min-w-0 flex-1">
        <span className="block break-words text-subheading text-text">
          {title}
        </span>
        {description && (
          <span className="block break-words text-small text-text-muted">
            {description}
          </span>
        )}
      </span>
      <span className="flex shrink-0 items-center gap-2">{trailing}</span>
    </li>
  );
}

const EFFECTS: {
  value: AutonomyRule["effect"];
  label: string;
  tone: BadgeTone;
}[] = [
  { value: "allow", label: "Runs on its own", tone: "success" },
  { value: "ask", label: "Asks first", tone: "warning" },
  { value: "block", label: "Never", tone: "danger" },
];
const effectOf = (e: string) =>
  EFFECTS.find((x) => x.value === e) ?? {
    value: e,
    label: e,
    tone: "neutral" as BadgeTone,
  };

const OUTCOMES: Record<string, { label: string; tone: BadgeTone }> = {
  ran: { label: "Ran", tone: "success" },
  launched: { label: "Started", tone: "success" },
  fired: { label: "Alerted", tone: "primary" },
  asked: { label: "Asked", tone: "warning" },
  blocked: { label: "Blocked", tone: "danger" },
  failed: { label: "Failed", tone: "danger" },
  stopped: { label: "Stopped", tone: "neutral" },
};

const SOURCES: Record<string, string> = {
  errand_plan: "an errand",
  errand_step: "an errand",
  automation: "a trigger",
  watch: "a watch",
  computer_task: "a computer task",
};

/** A rule's target, in words: every use of the tool, or one site, app or kind of action. */
function targetLabel(target: string): string {
  if (!target) return "Every use";
  const [kind, ...rest] = target.split(":");
  const value = rest.join(":");
  return kind === "site"
    ? `On ${value}`
    : kind === "app"
      ? `In ${value}`
      : kind === "action"
        ? `To ${value}`
        : target;
}

/**
 * AutonomyPage is what Jarvis may do without asking (the household's tool rules) and what it
 * did or asked on its own (the activity log; docs/autonomy/PLAN.md P3). Any member reads the
 * rules and their own activity; a household admin changes rules and sees everyone's activity.
 */
export default function AutonomyPage() {
  const { activeHouseholdId: hh } = useAuth();
  return (
    <div className="mx-auto max-w-3xl space-y-4">
      <PageHeader
        title="Autonomy"
        description="What Jarvis may do without asking, and what it did on its own."
      />
      {hh && <Rules hh={hh} />}
      {hh && <Activity hh={hh} />}
    </div>
  );
}

function Rules({ hh }: { hh: string }) {
  const qc = useQueryClient();
  const key = ["autonomy", hh];
  const q = useQuery({ queryKey: key, queryFn: () => getAutonomy(hh) });
  const [tool, setTool] = useState("");
  const [effect, setEffect] = useState<AutonomyRule["effect"]>("allow");
  const [note, setNote] = useState("");
  const save = useMutation({
    mutationFn: () => putAutonomyRule(hh, { tool, effect, note }),
    onSuccess: () => {
      toast.success("Rule saved");
      setTool("");
      setNote("");
      void qc.invalidateQueries({ queryKey: key });
    },
    onError: (err) => toast.error(errorMessage(err, "Could not save the rule")),
  });
  const remove = useMutation({
    mutationFn: (id: number) => deleteAutonomyRule(hh, id),
    onSuccess: () => {
      toast.success("Rule removed");
      void qc.invalidateQueries({ queryKey: key });
    },
    onError: (err) =>
      toast.error(errorMessage(err, "Could not remove the rule")),
  });
  const data = q.data;
  const rules = data?.rules ?? [];
  const tools = data?.tools ?? [];
  const picked = tools.find((t) => t.name === tool);

  return (
    <Card
      as="section"
      aria-labelledby="autonomy-rules"
      flush
      className="overflow-hidden"
    >
      <div className="px-4 pt-4 md:px-5 md:pt-5">
        <CardHeader
          id="autonomy-rules"
          title="Rules"
          description={
            <>
              Anything without a rule asks first, unless its tool is marked safe
              to run on its own. Auto-review also checks every action against
              your household&rsquo;s{" "}
              <Link
                to="/household"
                className="text-primary underline underline-offset-2"
              >
                rules in your own words
              </Link>
              .
              {data &&
                !data.can_edit &&
                " Only a household admin can change these."}
            </>
          }
        />
      </div>
      {q.isError ? (
        <ErrorState
          title="Couldn't load the rules"
          message={errorMessage(
            q.error,
            "Check your connection and try again.",
          )}
          onRetry={() => q.refetch()}
        />
      ) : q.isLoading ? (
        <SkeletonList rows={2} label="Loading the rules" />
      ) : rules.length === 0 ? (
        <EmptyState
          icon={<ShieldCheck size={20} />}
          title="No rules yet"
          description="Everything Jarvis would do in the background asks you first."
        />
      ) : (
        <List label="Rules">
          {rules.map((r) => {
            const e = effectOf(r.effect);
            return (
              <Row
                key={r.id}
                title={r.tool}
                description={[
                  targetLabel(r.target),
                  r.scope !== "household" && `for one ${r.scope}`,
                  r.note,
                ]
                  .filter(Boolean)
                  .join(" · ")}
                trailing={
                  <span className="flex items-center gap-2">
                    <Badge tone={e.tone}>{e.label}</Badge>
                    {data?.can_edit && (
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={`Remove the rule for ${r.tool}`}
                        disabled={remove.isPending}
                        onClick={() => remove.mutate(r.id)}
                      >
                        <Trash2 size={16} aria-hidden />
                      </Button>
                    )}
                  </span>
                }
              />
            );
          })}
        </List>
      )}

      {data?.can_edit && (
        <form
          className="space-y-3 border-t border-border px-4 py-5 md:px-5"
          aria-labelledby="autonomy-add"
          onSubmit={(e) => {
            e.preventDefault();
            save.mutate();
          }}
        >
          <h3 id="autonomy-add" className="text-body text-text">
            Add or change a rule
          </h3>
          <div className="grid gap-3 sm:grid-cols-2">
            <Select
              label="Tool"
              value={tool}
              placeholder="Choose a tool…"
              options={tools.map((t) => ({ value: t.name, label: t.name }))}
              onValueChange={setTool}
              hint={
                picked
                  ? [
                      picked.description,
                      picked.is_risky && "Marked risky.",
                      picked.run_without_confirmation &&
                        "Marked safe to run on its own.",
                    ]
                      .filter(Boolean)
                      .join(" ")
                  : tools.length === 0
                    ? "No tools found: are your nodes online?"
                    : undefined
              }
            />
            <Select
              label="Without asking"
              value={effect}
              options={EFFECTS.map((x) => ({ value: x.value, label: x.label }))}
              onValueChange={(v) => setEffect(v as AutonomyRule["effect"])}
            />
          </div>
          <Input
            label="Note (optional)"
            value={note}
            maxLength={500}
            onChange={(e) => setNote(e.target.value)}
          />
          <div className="flex justify-end">
            <Button type="submit" disabled={!tool || save.isPending}>
              Save rule
            </Button>
          </div>
        </form>
      )}
    </Card>
  );
}

function Activity({ hh }: { hh: string }) {
  const q = useQuery({
    queryKey: ["autonomy-activity", hh],
    queryFn: () => getAutonomyActivity(hh),
  });
  const everyone = q.data?.all_members === true;
  const members = useQuery({
    queryKey: ["household", hh, "members"],
    queryFn: () => listMembers(hh),
    enabled: everyone,
    retry: false,
  });
  const who = (e: AutonomyEvent) => {
    const m = members.data?.find((x) => x.user_id === e.user_id);
    return m ? m.display_name || m.username : null;
  };
  const events = q.data?.events ?? [];

  return (
    <Card
      as="section"
      aria-labelledby="autonomy-activity"
      flush
      className="overflow-hidden"
    >
      <div className="px-4 pt-4 md:px-5 md:pt-5">
        <CardHeader
          id="autonomy-activity"
          title="Activity"
          description={
            everyone
              ? "What Jarvis did or asked on its own, for everyone in the household."
              : "What Jarvis did or asked on its own for you."
          }
        />
      </div>
      {q.isError ? (
        <ErrorState
          title="Couldn't load the activity"
          message={errorMessage(
            q.error,
            "Check your connection and try again.",
          )}
          onRetry={() => q.refetch()}
        />
      ) : q.isLoading ? (
        <SkeletonList rows={3} label="Loading the activity" />
      ) : events.length === 0 ? (
        <EmptyState
          icon={<History size={20} />}
          title="Nothing yet"
          description="Errands, triggers and watches that run on their own show up here."
        />
      ) : (
        <List label="Activity">
          {events.map((e) => {
            const o = OUTCOMES[e.outcome] ?? {
              label: e.outcome,
              tone: "neutral" as BadgeTone,
            };
            const person = everyone ? who(e) : null;
            return (
              <Row
                key={e.id}
                title={
                  <>
                    {e.tool || "An action"}{" "}
                    <span className="text-text-muted">
                      from {SOURCES[e.source] ?? e.source}
                    </span>
                  </>
                }
                description={[
                  formatServerTime(e.created_at, {
                    dateStyle: "medium",
                    timeStyle: "short",
                  }),
                  person,
                  e.reason,
                ]
                  .filter(Boolean)
                  .join(" · ")}
                trailing={<Badge tone={o.tone}>{o.label}</Badge>}
              />
            );
          })}
        </List>
      )}
    </Card>
  );
}
