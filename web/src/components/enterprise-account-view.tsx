"use client";

import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";

export default function EnterpriseAccountView({
  username,
  email,
  displayName,
}: {
  username: string;
  email: string;
  displayName: string;
}) {
  return (
    <div className="space-y-6">
      <div>
        <h3 className="text-xl font-semibold tracking-tight">Enterprise Account</h3>
        <p className="text-sm text-muted-foreground mt-1">
          Your identity is managed by the enterprise gateway.
        </p>
      </div>

      <div className="rounded-lg border border-border bg-card p-5 space-y-3">
        <div className="space-y-1">
          <h4 className="font-medium">Managed upstream</h4>
          <p className="text-sm text-muted-foreground">
            Local profile and password changes are disabled for enterprise-managed users.
          </p>
        </div>
        <div className="grid grid-cols-1 sm:grid-cols-2 gap-4">
          <div className="space-y-1.5">
            <Label>Username</Label>
            <Input value={username} disabled />
          </div>
          <div className="space-y-1.5">
            <Label>Email</Label>
            <Input value={email} disabled />
          </div>
          <div className="space-y-1.5 sm:col-span-2">
            <Label>Display name</Label>
            <Input value={displayName} disabled />
          </div>
        </div>
      </div>
    </div>
  );
}
