# Languages and right-to-left text

## Interface in English, Urdu and Arabic

Every page can be shown in **English, اردو (Urdu) or العربية (Arabic)**. Urdu and Arabic pages are laid out right to left. Use the language links at the top of any page (or on the sign-in page). The choice is remembered in a cookie; the first time, the browser's language is used if it is one of these.

Translations are plain JSON files, one per language, in `internal/web/lang/` (`ur.json`, `ar.json`), mapping the English text to the translation. A phrase with no translation simply shows in English, and a test fails if a new phrase is added to a page without being translated. To fix a word, edit the JSON. To add a language, add a file, add it to `Languages` in `internal/web/i18n.go`, and send a pull request.

Messages that come from the JSON API stay in English, because scripts read them.

## Urdu and Arabic in PDF files

PDF export now handles right-to-left text: Arabic and Urdu letters join correctly, the ligature lam-alef is formed, text is laid out right to left, and Latin words and numbers inside it keep their order. This works for class, teacher, subject and room names.

Two details to know:

- The bundled font (DejaVu Sans) has the Arabic and Persian letters and most Urdu letters, but not **ہ (heh goal)** or **ے (yeh barree)**. Those two are drawn with the closest look-alikes. For perfect Urdu, point the program at a complete font, for example the free **Noto Naskh Arabic** (SIL Open Font Licence):

  ```bash
  PDF_FONT_REGULAR=/path/to/NotoNaskhArabic-Regular.ttf
  PDF_FONT_BOLD=/path/to/NotoNaskhArabic-Bold.ttf     # optional
  ```

  The font must contain the Arabic presentation forms (Noto Naskh Arabic does; Nastaliq fonts that rely on font features do not work with this method).
- Vowel marks (zabar, zer, pesh and similar) are left out of PDFs, because the PDF library cannot place them above or below letters.

The Excel export needs no special handling: Excel shows right-to-left text natively.
