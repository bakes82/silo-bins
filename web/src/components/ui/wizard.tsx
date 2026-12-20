import { ArrowLeft, ArrowRight, Check, Loader2 } from "lucide-react";
import type { ReactNode } from "react";

import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";

export interface WizardStepDef {
  id: string;
  title: string;
  subtitle?: string;
}

interface WizardStepperProps {
  steps: ReadonlyArray<WizardStepDef>;
  currentStep: number;
  /** Allow clicking directly to any step (ideal when editing an existing item or visiting completed steps). */
  allowJumpAll?: boolean;
  maxReachedStep?: number;
  onSelectStep: (stepIndex: number) => void;
  className?: string;
}

/**
 * Calm Apple Setup Assistant step bar for guided multi-step wizards.
 */
export function WizardStepper({
  steps,
  currentStep,
  allowJumpAll = false,
  maxReachedStep = currentStep,
  onSelectStep,
  className,
}: WizardStepperProps) {
  return (
    <nav aria-label="Wizard steps" className={cn("w-full", className)}>
      <ol className="flex flex-wrap items-center gap-1.5">
        {steps.map((step, idx) => {
          const isCurrent = idx === currentStep;
          const isCompleted = idx < currentStep;
          const canClick = allowJumpAll || idx <= Math.max(currentStep, maxReachedStep);
          return (
            <li key={step.id} className="flex items-center gap-1.5">
              <button
                type="button"
                disabled={!canClick}
                onClick={() => canClick && onSelectStep(idx)}
                aria-current={isCurrent ? "step" : undefined}
                className={cn(
                  "inline-flex items-center gap-2 rounded-full border px-2.5 py-1 text-xs font-medium transition-all",
                  isCurrent
                    ? "border-primary/45 bg-primary/12 text-foreground shadow-2xs"
                    : isCompleted
                      ? "border-border/80 bg-surface/60 text-foreground hover:bg-accent/70"
                      : canClick
                        ? "border-border/60 bg-transparent text-muted-foreground hover:bg-accent/50 hover:text-foreground"
                        : "border-border/40 bg-transparent text-muted-foreground/55 cursor-not-allowed",
                )}
              >
                <span
                  className={cn(
                    "flex h-4.5 w-4.5 shrink-0 items-center justify-center rounded-full text-[0.65rem] font-semibold tabular-nums",
                    isCurrent
                      ? "bg-primary text-primary-foreground"
                      : isCompleted
                        ? "bg-success/20 text-success-label"
                        : "bg-secondary text-muted-foreground",
                  )}
                >
                  {isCompleted ? <Check className="h-2.5 w-2.5" /> : idx + 1}
                </span>
                <span className="truncate">{step.title}</span>
              </button>
              {idx < steps.length - 1 && (
                <span
                  aria-hidden="true"
                  className="bg-border/80 hidden h-px w-3 sm:inline-block"
                />
              )}
            </li>
          );
        })}
      </ol>
      {steps[currentStep]?.subtitle && (
        <p className="text-muted-foreground mt-2 text-xs leading-relaxed">
          {steps[currentStep].subtitle}
        </p>
      )}
    </nav>
  );
}

interface WizardFooterProps {
  currentStep: number;
  totalSteps: number;
  busy?: boolean;
  canAdvance?: boolean;
  submitLabel: string;
  savingLabel?: string;
  onCancel: () => void;
  onBack: () => void;
  onNext: () => void;
  /** Optional extra control (e.g., Save directly on any step when editing). */
  extraAction?: ReactNode;
  className?: string;
}

export function WizardFooter({
  currentStep,
  totalSteps,
  busy = false,
  canAdvance = true,
  submitLabel,
  savingLabel = "Saving...",
  onCancel,
  onBack,
  onNext,
  extraAction,
  className,
}: WizardFooterProps) {
  const isFirst = currentStep === 0;
  const isLast = currentStep >= totalSteps - 1;

  return (
    <div
      className={cn(
        "border-border bg-card/95 flex shrink-0 flex-wrap items-center justify-between gap-3 border-t px-6 py-3.5",
        className,
      )}
    >
      <div className="flex flex-wrap items-center gap-2">
        <Button type="button" variant="outline" size="sm" disabled={busy} onClick={onCancel}>
          Cancel
        </Button>
        {!isFirst && (
          <Button type="button" variant="ghost" size="sm" disabled={busy} onClick={onBack}>
            <ArrowLeft className="h-3.5 w-3.5" />
            Back
          </Button>
        )}
      </div>

      <span className="text-muted-foreground hidden text-xs tabular-nums sm:inline">
        Step {currentStep + 1} of {totalSteps}
      </span>

      <div className="flex flex-wrap items-center gap-2">
        {extraAction}
        {!isLast ? (
          <Button
            key="wizard-next"
            type="button"
            size="sm"
            disabled={busy || !canAdvance}
            onClick={onNext}
          >
            Continue
            <ArrowRight className="h-3.5 w-3.5" />
          </Button>
        ) : (
          <Button
            key="wizard-submit"
            type="submit"
            size="sm"
            disabled={busy || !canAdvance}
          >
            {busy ? (
              <>
                <Loader2 className="h-3.5 w-3.5 animate-spin" />
                {savingLabel}
              </>
            ) : (
              submitLabel
            )}
          </Button>
        )}
      </div>
    </div>
  );
}
