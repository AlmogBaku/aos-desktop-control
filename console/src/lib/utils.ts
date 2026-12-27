import { clsx, type ClassValue } from "clsx";
import { twMerge } from "tailwind-merge";

// cn merges class names (shadcn convention): clsx for conditionals, tailwind-merge
// to dedupe conflicting Tailwind utilities.
export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}
