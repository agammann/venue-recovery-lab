# Spokane Arena concert calendar

[events.csv](events.csv) contains the dates and event names for all 16 entries in the Concerts section of the Spokane Public Facilities District’s [2015 Year End Report, printed page 39](https://www.spokanepfd.org/documents/2015yer.pdf#page=22). These are historical listings.

The two columns come from the [venue warehouse transcription](https://github.com/agammann/venue-data-warehouse/blob/497d332920b405345dc6248fe29e4be0e8eaafb8/data/spokane/concerts.csv). Dates use the report year and ISO format. Event names retain the district’s abbreviations. The file omits financial columns and totals. The source does not give show cues or start times in this table.

The recovery check uses the exact file bytes. To reproduce them, keep the first two columns and the header in report order. Use UTF-8 without a byte order mark, LF line endings and a final newline. The SHA-256 in [events.csv.sha256](events.csv.sha256) checks this CSV only. Keep a separate trusted checksum when protecting your own files.
