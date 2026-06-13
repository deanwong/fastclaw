"use client";

import * as React from "react";
import { getMe } from "@/lib/api";

export function shouldMaskEnterpriseAccount(me?: { managedByGateway?: boolean } | null): boolean {
  return Boolean(me?.managedByGateway);
}

export function useSettingsAccess() {
  const [isSuperAdmin, setIsSuperAdmin] = React.useState(false);
  const [maskEnterpriseAccount, setMaskEnterpriseAccount] = React.useState(false);

  React.useEffect(() => {
    let cancelled = false;
    getMe()
      .then((next) => {
        if (!cancelled) {
          setIsSuperAdmin(next?.user?.role === "super_admin");
          setMaskEnterpriseAccount(shouldMaskEnterpriseAccount(next));
        }
      })
      .catch(() => {
        if (!cancelled) {
          setIsSuperAdmin(false);
          setMaskEnterpriseAccount(false);
        }
      });
    return () => {
      cancelled = true;
    };
  }, []);

  return {
    isSuperAdmin,
    maskEnterpriseAccount,
    showAccountSettings: !maskEnterpriseAccount,
  };
}
