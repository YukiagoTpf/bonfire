import type { Place } from "../parts";
import { FoldH } from "./FoldH";
import { PhoneH } from "./PhoneH";

/** Layout H entry (phone + Fold): bundled together so desktop never downloads it and phone/fold avoid tiny split fragments. */
export function LayoutH({ form, initial, onPlace }: { form: "phone" | "fold"; initial?: Place; onPlace?: (place: Place) => void }) {
  return form === "fold" ? <FoldH key="fold" initial={initial} onPlace={onPlace} /> : <PhoneH key="phone" initial={initial} onPlace={onPlace} />;
}
