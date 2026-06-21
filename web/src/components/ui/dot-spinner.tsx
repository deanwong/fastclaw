import * as React from "react"
import { cn } from "@/lib/utils"

export function DotSpinner({ className }: { className?: string }) {
  return (
    <div className={cn("inline-flex items-center justify-center", className)}>
      <svg
        viewBox="0 0 24 24"
        fill="currentColor"
        className="w-full h-full animate-spin"
        style={{ animationTimingFunction: "steps(8, end)", animationDuration: "0.8s" }}
      >
        <circle cx="12" cy="2" r="2" opacity="0.2" />
        <circle cx="19.07" cy="4.93" r="2" opacity="0.3" />
        <circle cx="22" cy="12" r="2" opacity="0.4" />
        <circle cx="19.07" cy="19.07" r="2" opacity="0.5" />
        <circle cx="12" cy="22" r="2" opacity="0.6" />
        <circle cx="4.93" cy="19.07" r="2" opacity="0.7" />
        <circle cx="2" cy="12" r="2" opacity="0.8" />
        <circle cx="4.93" cy="4.93" r="2" opacity="1" />
      </svg>
    </div>
  )
}
