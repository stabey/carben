import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { isMyGo, onLocaleChange } from "mygo-runtime";
import { displayLocale } from "./i18n";
import "./style.css";

document.documentElement.lang = displayLocale;
// Reload just the view to refresh static menus, labels and locale formatters.
// App restores its session selection and search state from Desktop.
if (isMyGo()) onLocaleChange(() => window.location.reload());

const isTray = new URLSearchParams(window.location.search).has("tray");
const root = createRoot(document.getElementById("root")!);

void (isTray
  ? import("./Tray").then(({ TrayApp }) => {
      root.render(
        <StrictMode>
          <TrayApp />
        </StrictMode>,
      );
    })
  : import("./App").then(({ App }) => {
      root.render(
        <StrictMode>
          <App />
        </StrictMode>,
      );
    }));
