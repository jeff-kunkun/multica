import { api } from "@multica/core/api";
import { createKunPasswordAPI } from "@multica/core/api/kun-password";

export type { KunPasswordConfig } from "@multica/core/api/kun-password";
export const kunPasswordAPI = createKunPasswordAPI(() => api.getBaseUrl());
