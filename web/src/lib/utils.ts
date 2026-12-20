import { type ClassValue, clsx } from "clsx";
import { extendTailwindMerge } from "tailwind-merge";

const twMerge = extendTailwindMerge({
  extend: {
    conflictingClassGroups: {
      px: ["ps", "pe"],
      mx: ["ms", "me"],
      "inset-x": ["start", "end"],
      "border-w-x": ["border-w-s", "border-w-e"],
      "border-color-x": ["border-color-s", "border-color-e"],
      "scroll-px": ["scroll-ps", "scroll-pe"],
      "scroll-mx": ["scroll-ms", "scroll-me"],
    },
  },
});

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs));
}
