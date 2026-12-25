import { Link } from "react-router-dom";
import { BrainCircuit } from "lucide-react";
import type { BrainProblem, SetupJob } from "@/api/auth";
import { Banner, Button, buttonStyles, toast } from "@/components/ui";
import { brainOf } from "@/components/brain/brain";
import { useLocalBrain } from "@/components/brain/useLocalBrain";
import { ProgressBar } from "@/components/models/ui";
import { useLabels, usePutLabels } from "@/hooks/useModelManager";
import { useSetupState } from "@/hooks/useSetup";
import { errorMessage } from "@/lib/errors";

/**
 * The brain-down banner at the top of every page (SIMPLE-SETUP N7, BrainProblem): while the live
 * cloud brain refuses requests, it says why in plain words and offers the fixes, among them
 * "Switch to this computer for now". While live runs here for now, it offers the cloud brain back.
 */
export default function BrainBanner() {
  const { data } = useSetupState();
  const p = data?.brain_problem;
  const back = data?.brain_switch_back;
  if (p) {
    // Switched for now but the model is still downloading: its progress instead of the button.
    // The job stays "ready" while the cloud label still answers, so look for its install, not its state.
    const job = back
      ? data?.jobs?.find((j) => j.job === "llm" && (j.state === "downloading" || ["queued", "running"].includes(j.install?.state ?? "")))
      : undefined;
    return <ProblemBanner p={p} downloading={job?.install} switching={!!job} />;
  }
  return back ? <SwitchBackBanner back={back} /> : null;
}

function Shell({ children }: { children: React.ReactNode }) {
  // Outside the page's scroll area, so full-height pages (chat) don't cover it.
  return <div className="shrink-0 px-4 pt-4 md:px-6 md:pt-6">{children}</div>;
}

function ProblemBanner({ p, downloading, switching }: { p: BrainProblem; downloading?: SetupJob["install"]; switching: boolean }) {
  return (
    <Shell>
      <Banner
        role="alert"
        tone="warning"
        icon={<BrainCircuit size={20} />}
        title="Jarvis can't think right now"
        actions={
          <>
            {p.kind === "credit" && p.billing_url && p.company && (
              <a
                href={p.billing_url}
                target="_blank"
                rel="noreferrer"
                className={buttonStyles({ variant: "primary", size: "sm" })}
              >
                Add credit at {p.company}
              </a>
            )}
            <Link
              to="/admin/brain"
              className={buttonStyles({
                variant: p.kind === "credit" ? "secondary" : "primary",
                size: "sm",
              })}
            >
              Use a different brain
            </Link>
            {!switching && <SwitchHereButton />}
          </>
        }
      >
        {p.reason} Until it's fixed, Jarvis can still turn on lights, set timers and play music, but can't answer
        questions.
        {switching && (
          <span className="mt-2 block space-y-1">
            <span className="block text-small text-text-muted">Getting this computer ready to think. Jarvis switches by itself when it's done.</span>
            {downloading && (
              <ProgressBar value={downloading.bytes_done} max={downloading.bytes_total} label="Downloading this computer's brain" />
            )}
          </span>
        )}
      </Banner>
    </Shell>
  );
}

/** SwitchHereButton is "Switch to this computer for now": hidden when this computer can't run a brain. */
function SwitchHereButton() {
  const { local, switchHere, put } = useLocalBrain();
  const labels = useLabels();
  if (!local) return null;
  async function go() {
    // Background's engine now, restored on switching back.
    const bg = labels.data?.labels.find((l) => l.label === "background")?.config.engine || "shared";
    try {
      if (await switchHere(bg)) toast.success(local!.installed ? "Jarvis now thinks on this computer" : "Downloading a brain for this computer");
    } catch (err) {
      toast.error(`Couldn't switch to this computer: ${errorMessage(err)}`);
    }
  }
  return (
    <Button variant="secondary" size="sm" onClick={go} loading={put.isPending} disabled={labels.isLoading}>
      Switch to this computer for now
    </Button>
  );
}

function SwitchBackBanner({ back }: { back: string }) {
  const labels = useLabels();
  const put = usePutLabels();
  const live = labels.data?.labels.find((l) => l.label === "live")?.config;
  // Only once live runs here: during the download the cloud brain still answers (or the problem shows).
  if (live?.engine !== "local") return null;
  const name = brainOf({ ...live, engine: "remote" })?.name ?? "the cloud brain";
  async function switchBack() {
    try {
      await put.mutateAsync({ live: { engine: "remote" }, background: { engine: back } });
      toast.success(`Jarvis thinks with ${name} again`);
    } catch (err) {
      toast.error(`Couldn't switch back: ${errorMessage(err)}`);
    }
  }
  return (
    <Shell>
      <Banner
        tone="primary"
        icon={<BrainCircuit size={20} />}
        title="Jarvis is thinking on this computer for now"
        actions={
          <Button variant="primary" size="sm" onClick={switchBack} loading={put.isPending}>
            Switch back to {name}
          </Button>
        }
      >
        Jarvis remembers your {name} brain. Switch back once it's fixed.
      </Banner>
    </Shell>
  );
}
