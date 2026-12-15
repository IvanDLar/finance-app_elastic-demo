import { apiFetch } from "../telemetry";

export type SharedTransaction = {
  id: string;
  user_id: string;
  description: string;
  payee: string;
  amount: string;
  currency: string;
  category: string;
  transaction_date: string;
};

export type SharedComment = {
  id: string;
  user_id: string;
  body: string;
  created_at: string;
};

export function sharedCall(
  userId: string,
  path: string,
  init: RequestInit = {},
  operation = "shared-spaces.request",
) {
  return apiFetch(
    path,
    {
      ...init,
      headers: {
        ...Object.fromEntries(new Headers(init.headers).entries()),
        "X-Demo-User-ID": userId,
      },
    },
    operation,
  );
}

export const sharedRequestId = () => crypto.randomUUID();
