import { outcomeUnknown } from "../api/gm";
import { errorMessage } from "./errors";

export async function onceOnly(write: () => Promise<void>, whereToCheck: string): Promise<void> {
  try {
    await write();
  } catch (err) {
    if (!outcomeUnknown(err)) throw err;
    throw new Error(`${errorMessage(err)}这次操作可能已经生效，请先${whereToCheck}，不要直接重试。`);
  }
}
