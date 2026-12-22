import { putTimeZone } from "./api";
import { browserZone, setUserZone } from "./goalSchedule";

/** Tells core which zone this device is in, and picks up the zone in use. */
export function reportTimeZone() {
  putTimeZone({ detected: browserZone() }).then(
    (z) => setUserZone(z.zone),
    () => {},
  );
}
