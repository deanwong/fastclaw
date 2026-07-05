"use client";

import { useEffect, useState } from "react";
import { GroupManagementDialog } from "@/components/group-management-dialog";
import { getStatus } from "@/lib/api";
import { useLocale } from "@/i18n";

export default function AdminGroupsPage() {
  const { t } = useLocale();
  const [isAdmin, setIsAdmin] = useState(false);

  useEffect(() => {
    let aborted = false;
    getStatus()
      .then((status) => {
        if (!aborted) setIsAdmin(!!status?.isAdmin);
      })
      .catch(() => {
        if (!aborted) setIsAdmin(false);
      });
    return () => {
      aborted = true;
    };
  }, []);

  return (
    <div className="p-6 space-y-6 max-w-6xl mx-auto">
      <div>
        <h2 className="text-2xl font-semibold tracking-tight">{t("groups.title")}</h2>
        <p className="text-sm text-muted-foreground mt-1">
          {t("groups.systemSubtitle")}
        </p>
      </div>
      <GroupManagementDialog
        open
        embedded
        isAdmin={isAdmin}
        scopeFilter="system"
        onOpenChange={() => {}}
      />
    </div>
  );
}
