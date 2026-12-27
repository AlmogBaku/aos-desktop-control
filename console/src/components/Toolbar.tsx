import { useState } from "react";
import { Circle, Square, Info, Maximize, NotebookPen } from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import {
  Popover,
  PopoverContent,
  PopoverTrigger,
} from "@/components/ui/popover";
import {
  HoverCard,
  HoverCardContent,
  HoverCardTrigger,
} from "@/components/ui/hover-card";
import { cn } from "@/lib/utils";
import type { ConnState } from "./VncScreen";
import { ConnectionPill } from "./ConnectionPill";
import { RecTimer } from "./RecTimer";
import type { RecordingState } from "@/lib/useRecording";

interface ToolbarProps {
  conn: ConnState;
  onReconnect: () => void;
  rec: RecordingState;
  onRecord: () => void;
  onStop: () => void;
  onRename: (name: string) => void;
  onNotes: (notes: string) => void;
  /** When undefined the fullscreen button is hidden (host doesn't offer fullscreen). */
  onFullscreen?: () => void;
}

// Toolbar: Record / Stop / timer / connection pill.
// While recording the bar takes --rec-wash background.
export function Toolbar(props: ToolbarProps) {
  const { rec } = props;
  const recording = rec.state !== "idle";

  const [nameDraft, setNameDraft] = useState(rec.name);
  const [notesDraft, setNotesDraft] = useState(rec.notes);

  // Adopt server-driven name changes into the draft (reload re-sync).
  const [lastServerName, setLastServerName] = useState(rec.name);
  if (rec.name !== lastServerName) {
    setLastServerName(rec.name);
    setNameDraft(rec.name);
  }

  return (
    <header
      className={cn(
        "flex h-12 shrink-0 items-center justify-between gap-4 border-b px-4 transition-colors",
        recording
          ? "bg-[var(--rec-wash)]"
          : "bg-[var(--card)]",
      )}
    >
      {/* Left: connection pill */}
      <div className="flex items-center gap-4">
        <ConnectionPill state={props.conn} onReconnect={props.onReconnect} />
      </div>

      {/* Center: recording cluster */}
      <div className="flex items-center gap-3">
        {!recording ? (
          <Button onClick={props.onRecord} data-testid="record-btn">
            <Circle className="size-4 fill-current" />
            Record
          </Button>
        ) : (
          <div className="flex items-center gap-2">
            <span className="flex items-center gap-2 text-sm font-medium text-[var(--rec-ink)]">
              <Circle className="size-3 fill-current text-[var(--rec)]" />
              Recording
            </span>
            <RecTimer state={rec.state} seedMs={rec.seedElapsed} />
            <Button
              variant="outline"
              size="sm"
              onClick={props.onStop}
              data-testid="stop-btn"
            >
              <Square className="size-4" />
              Stop
            </Button>
            <Input
              className="h-8 w-52"
              value={nameDraft}
              aria-label="Session name"
              placeholder="Name this session (e.g. Patient lookup)"
              onChange={(e) => setNameDraft(e.target.value)}
              onBlur={() => props.onRename(nameDraft || rec.name)}
              onKeyDown={(e) => e.key === "Enter" && props.onRename(nameDraft || rec.name)}
            />
            <Popover>
              <PopoverTrigger asChild>
                <Button variant="outline" size="sm">
                  <NotebookPen className="size-4" />
                  Notes
                  {rec.notes && (
                    <Badge
                      variant="secondary"
                      aria-label="has notes"
                      className="size-2 rounded-full p-0"
                    />
                  )}
                </Button>
              </PopoverTrigger>
              <PopoverContent className="w-80">
                <label className="flex flex-col gap-2 text-sm">
                  <span className="font-medium">Optional notes</span>
                  <span className="text-[var(--muted-foreground)]">
                    Context for whoever reviews this recording.
                  </span>
                  <textarea
                    className="min-h-24 rounded-[var(--radius-md)] border border-[var(--border)] bg-[var(--background)] p-2"
                    value={notesDraft}
                    onChange={(e) => setNotesDraft(e.target.value)}
                    onBlur={() => props.onNotes(notesDraft)}
                  />
                </label>
              </PopoverContent>
            </Popover>
          </div>
        )}
        <HoverCard openDelay={120} closeDelay={80}>
          <HoverCardTrigger asChild>
            <button
              aria-label="What is recording for?"
              className="text-[var(--muted-foreground)] transition-colors hover:text-[var(--foreground)]"
            >
              <Info className="size-4" />
            </button>
          </HoverCardTrigger>
          <HoverCardContent className="w-80">
            <div className="flex flex-col gap-2 text-sm">
              <div className="flex items-center gap-2 font-medium">
                <Info className="size-4 text-[var(--info,var(--primary))]" />
                What is recording for?
              </div>
              <p className="text-[var(--muted-foreground)]">
                Recordings teach our AI how this workflow is done — your screen,
                clicks, and narration become training examples so it can learn the
                steps and support your team.
              </p>
              <p className="text-[var(--muted-foreground)]">
                Talk through your{" "}
                <span className="font-medium text-[var(--foreground)]">reasoning</span> as
                you work; that&apos;s the part the AI learns most from.
              </p>
            </div>
          </HoverCardContent>
        </HoverCard>
      </div>

      {/* Right: session id + fullscreen */}
      <div className="flex items-center gap-4">
        {rec.sessionId && (
          <span className="tabular text-xs text-[var(--muted-foreground)]">
            {rec.sessionId}
          </span>
        )}
        {props.onFullscreen && (
          <button
            aria-label="Toggle fullscreen"
            className="text-[var(--muted-foreground)] hover:text-[var(--foreground)]"
            onClick={props.onFullscreen}
          >
            <Maximize className="size-4" />
          </button>
        )}
      </div>
    </header>
  );
}
