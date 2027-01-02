import type { ComponentProps } from "react";
import { cn } from "@/lib/utils";

const LOOKS = {
  primary: "bg-primary text-primary-foreground hover:bg-primary-hover",
  rec: "bg-rec text-rec-foreground hover:opacity-90",
  quiet: "border bg-card text-foreground hover:bg-muted",
  tool: "w-9 border bg-card px-0 text-foreground hover:bg-muted pointer-coarse:w-11",
  icon: "w-9 px-0 text-muted-foreground hover:bg-muted hover:text-foreground pointer-coarse:w-11",
};

/** One button. 36 px high with a mouse, 44 px with a finger, as in the chat. */
export function Button({ look = "primary", className, ...props }: ComponentProps<"button"> & { look?: keyof typeof LOOKS }) {
  return (
    <button
      type="button"
      className={cn(
        "inline-flex h-9 shrink-0 cursor-pointer items-center justify-center gap-2 rounded-lg px-4 text-sm font-medium whitespace-nowrap transition-colors outline-none select-none",
        "focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-card",
        "disabled:cursor-default disabled:opacity-60 pointer-coarse:h-11 [&_svg]:size-4 [&_svg]:shrink-0",
        LOOKS[look],
        className,
      )}
      {...props}
    />
  );
}
