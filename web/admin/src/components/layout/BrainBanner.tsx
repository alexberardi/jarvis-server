import { Link } from "react-router-dom";
import { BrainCircuit } from "lucide-react";
import { Banner, buttonStyles } from "@/components/ui";
import { useSetupState } from "@/hooks/useSetup";

/**
 * The brain-down banner at the top of every page (SIMPLE-SETUP N7, BrainProblem): while the live
 * cloud brain refuses requests, it says why in plain words and offers the fixes.
 */
export default function BrainBanner() {
  const { data } = useSetupState();
  const p = data?.brain_problem;
  if (!p) return null;
  // Outside the page's scroll area, so full-height pages (chat) don't cover it.
  return (
    <div className="shrink-0 px-4 pt-4 md:px-6 md:pt-6">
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
          </>
        }
      >
        {p.reason} Until it's fixed, Jarvis can't answer questions.
      </Banner>
    </div>
  );
}
