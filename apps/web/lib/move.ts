// Move mode (internal/move): before the final export to a new server, an
// admin freezes this one. While it moves, every write answers 503 with code
// "moving", checks and sending pause, and the web app shows a banner and
// makes its forms read-only. Reads, such as public status pages, go on.

import { errorCode, request } from "./api";
import { change } from "./session";

export { MOVING_EVENT } from "./session";

export const MOVE_URL = "/api/admin/transfer/move";

// The error code of a write refused during a move.
export const MOVING_CODE = "moving";

// moved_to is the new server's URL once a direct transfer to it finished,
// or once an admin announced it; announced_at is when agents started being
// told to follow it there. same_url is set when moved_to is this server's
// own URL: the move kept the domain, so only the DNS has to change.
export type MoveState = { moving: boolean; since?: string; moved_to?: string; announced_at?: string; same_url?: boolean };

export const NOT_MOVING: MoveState = { moving: false };

export function isMoving(err: unknown): boolean {
  return errorCode(err) === MOVING_CODE;
}

export function getMove(): Promise<MoveState> {
  return request<MoveState>("GET", "/api/move");
}

export function startMove(): Promise<MoveState> {
  return change<MoveState>("POST", MOVE_URL);
}

export function cancelMove(): Promise<MoveState> {
  return change<MoveState>("DELETE", MOVE_URL);
}

// announceMove checks that the server at url is this instance (it restored
// this server's export), then tells agents to follow the master there.
// Refused with code "url", "same_url", "identity" or "not_moving".
export function announceMove(url: string): Promise<MoveState> {
  return change<MoveState>("POST", "/api/admin/transfer/announce", { url });
}
