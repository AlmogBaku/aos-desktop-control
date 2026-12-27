import {
  Dialog,
  DialogContent,
  DialogTitle,
  DialogDescription,
} from "@/components/ui/dialog";
import { Button } from "@/components/ui/button";
import { getRetentionDays } from "@/lib/deploymentFlags";

interface Props {
  open: boolean;
  onConfirm: () => void;
  onCancel: () => void;
}

function buildNotice(): string {
  const retentionDays = getRetentionDays();
  const retentionText =
    retentionDays !== null
      ? `Kept ${retentionDays} days`
      : "Kept for the deployment's retention period";

  return (
    `While Record is on: everything shown on this desktop, including other tabs and page titles; ` +
    `what you click and type (values hidden); the addresses of the web requests your pages make (not their contents). ` +
    `${retentionText}, read by the case's archiver.`
  );
}

// StartRecordingDialog presents the capture notice and two actions.
// No mic gate; no HIPAA/clinical text; no session-name input.
export function StartRecordingDialog({ open, onConfirm, onCancel }: Props) {
  return (
    <Dialog open={open} onOpenChange={(o) => !o && onCancel()}>
      <DialogContent className="sm:max-w-md">
        <DialogTitle>Start a recording</DialogTitle>
        <DialogDescription>{buildNotice()}</DialogDescription>

        <div className="flex justify-end gap-2 pt-4">
          <Button variant="secondary" onClick={onCancel}>
            Not now
          </Button>
          <Button onClick={onConfirm}>Start recording</Button>
        </div>
      </DialogContent>
    </Dialog>
  );
}
