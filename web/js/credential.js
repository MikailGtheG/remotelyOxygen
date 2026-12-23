// Kennwort der laufenden Anmeldung, nur im Arbeitsspeicher dieses Tabs: für „Am Rechner anmelden“ und die
// Wiederanmeldung nach der Windows-Anmeldung. Es landet weder in localStorage noch im Agenten und verschwindet
// beim Abmelden, beim Ablauf der Sitzung, beim Neuladen und beim Schließen des Tabs.
let secret = null;

export function keep(user, password) { secret = { user, password }; }
export function drop() { secret = null; }
export const current = () => secret;
