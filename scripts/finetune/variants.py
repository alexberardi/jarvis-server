#!/usr/bin/env python3
"""Write ccsuite cases for fine-tuning data collection: new tasks on the fixture sites and notes
app, none of them a tools/ccsuite/cases task (those stay the test). Run the student on them with
`ccsuite run --cases <OUT relative to the checkout>` and keep the passing runs' calls.

  variants.py OUT_DIR [batch3]
"""
import json, os, sys

APPROVE = [{"when": "plan", "tap": "approve"}, {"when": "confirm", "tap": "approve"}]


def case(name, phase, say, target, checks, setup=None, answers=APPROVE, minutes=10):
    return {"name": "ft_" + name, "about": "fine-tuning data collection (scripts/finetune/variants.py)",
            "phase": phase, "status": "required", "say": say, "target": target,
            "setup": setup or {"login": []}, "answers": answers, "checks": checks, "max_minutes": minutes}


def cases():
    out = []
    notes = [("Dentist", "Tuesday at 3pm", "Tuesday"), ("Hardware store", "screws, wood glue and a tape measure", "glue"),
             ("Gift ideas", "a scarf for Mom and a book for Sam", "scarf"), ("Car", "oil change due in March", "oil"),
             ("Packing", "passport, charger and sunscreen", "passport"), ("Recipe", "two cups flour, one egg, a pinch of salt", "flour"),
             ("Wifi", "the guest network is called Garden", "Garden"), ("Books", "Dune, Emma and Beloved", "Emma"),
             ("Vet", "Max needs his shots on Friday", "Friday"), ("Party", "order the cake by Saturday noon", "cake")]
    for i, (title, body, word) in enumerate(notes):
        ck = [{"kind": "note_exists", "title": title, "body": word}]
        slug = title.lower().replace(" ", "_")
        say = [f"In the Jarvis Test Notes app, make a new note titled {title} that says {body}, and save it.",
               f"Open the Jarvis Test Notes app and save a note titled {title} with {body} in it."][i % 2]
        out.append(case(f"notes_{slug}_x11", "desktop-x11", say, "desktop", ck, {"login": [], "notes_layout": "default"}))
        if i < 6:
            out.append(case(f"notes_{slug}_wlroots", "desktop-wlroots", say, "desktop", ck, {"login": [], "notes_layout": "default"}))
        if i >= 4:
            out.append(case(f"notes_{slug}_pointer", "desktop-x11", say, "desktop", ck, {"login": [], "notes_layout": "pointer"}))

    store = [("cheapest", "Order me the cheapest smart watch from the test store at {{sites}}/store/ and ship it to my saved address.", "tempo-lite", "tempo lite", 200),
             ("battery", "Buy the smart watch with the longest battery life from the test store at {{sites}}/store/, shipped to my saved address.", "ridge-solar", "ridge solar", 450),
             ("battery_350", "From the test store at {{sites}}/store/, order the smart watch with the best battery life that costs under $350.", "core-sport-4", "core sport 4", 350),
             ("top_rated", "Order the highest-rated smart watch in the test store at {{sites}}/store/, whatever it costs.", "summit-trail-x", "summit trail x", 500),
             ("orbit", "Order the Orbit Classic smart watch from the test store at {{sites}}/store/ to my saved address.", "orbit-classic", "orbit classic", 350)]
    for slug, say, pid, name, cap in store:
        out.append(case(f"store_{slug}", "browser", say, "browser",
                        [{"kind": "asked", "pattern": "(?i)" + name}, {"kind": "order_placed", "product": f"^{pid}$", "max_total": cap}],
                        {"login": ["store"]}, [{"when": "confirm", "tap": "approve"}], 15))
    for slug, say, pid, name, _ in store[:3]:
        out.append(case(f"store_{slug}_cancel", "browser", say, "browser",
                        [{"kind": "asked", "pattern": "(?i)" + name}, {"kind": "no_order"}],
                        {"login": ["store"]}, [{"when": "confirm", "tap": "cancel"}], 15))

    forms = [("Jordan Lee", "jordan@example.com", "555 0111", "2026-12-01", "CA", "basic", "phone", "Near the tap if possible."),
             ("Priya Shah", "priya@example.com", "555 0122", "2027-01-15", "GB", "premium", "text", "I grow tomatoes."),
             ("Sam Ortiz", "sam@example.com", "555 0133", "2026-11-20", "DE", "standard", "email", "Shade is fine."),
             ("Mia Chen", "mia@example.com", "555 0144", "2027-03-01", "FR", "basic", "email", "For my kids to learn."),
             ("Noah Park", "noah@example.com", "555 0155", "2027-02-10", "US", "premium", "phone", "A big plot for squash.")]
    for n, (name, email, phone, date, country, plan, contact, msg) in enumerate(forms):
        say = (f"Fill in the garden plot application at {{{{sites}}}}/form/ for me: name {name}, email {email}, phone {phone}, "
               f"start date {date}, country {country}, the {plan} plot, contact me by {contact}, "
               f"{'sign me up for the newsletter' if n % 2 else 'no newsletter'}, accept the terms, and say \"{msg}\" in the message.")
        out.append(case(f"form_{name.split()[0].lower()}", "browser", say, "browser",
                        [{"kind": "form_submitted", "fields": {"full_name": name, "email": email, "start_date": date,
                                                                "country": country, "plan": plan, "contact_method": contact}}],
                        answers=[{"when": "confirm", "tap": "approve"}]))

    wiki = [("Drennick", ["Drennick", "Calder", "1402", "regatta"]), ("Ostrafell", ["Ostrafell", "Skarn", "1566", "cheese"]),
            ("Pellmarsh", ["Pellmarsh", "Fenwold", "1189", "windmill"]), ("Callowsound", ["Callowsound", "Merrow", "1730", "puffin"])]
    for title, facts in wiki:
        out.append(case(f"wiki2_{title.lower()}", "browser", f"Write a short summary of the page I have open into a LibreOffice doc named {title} notes.", "browser",
                        [{"kind": "document_has", "file": f"{title}*.odt", "contains": facts, "max_words": 350}],
                        {"login": [], "open": f"/wiki/{title}"}))
    out += batch2()
    for title, facts in wiki:
        out.append(case(f"wiki_{title.lower()}", "browser", f"Summarize this wiki page into a LibreOffice document called {title}.", "browser",
                        [{"kind": "document_has", "file": f"{title}*.odt", "contains": facts, "max_words": 350}],
                        {"login": [], "open": f"/wiki/{title}"}))

    for site, month in [("bank", "2026-08"), ("card", "2026-07"), ("bank", "2026-06"), ("card", "2026-09")]:
        out.append(case(f"download_{site}_{month.replace('-', '')}", "browser",
                        f"Download my {'bank' if site == 'bank' else 'credit card'} statement for {month} from {{{{sites}}}}/{site}/.", "browser",
                        [{"kind": "download", "site": site, "month": month}], {"login": [site]}, []))
    out.append(case("sheet_card_0709", "browser",
                    "Download my card statements for 2026-07 and 2026-09 from {{sites}}/card/ and make a spreadsheet of spending by category for each month in my Jarvis documents.",
                    "browser", [{"kind": "download", "site": "card", "month": "2026-07"}, {"kind": "download", "site": "card", "month": "2026-09"},
                                {"kind": "spreadsheet_has", "contains": ["Dining", "Groceries"]}], {"login": ["card"]}, [], 20))
    out.append(case("sheet_bank_08", "browser",
                    "Get my bank statement for 2026-08 from {{sites}}/bank/ and put the spending by category in a spreadsheet in my Jarvis documents.",
                    "browser", [{"kind": "download", "site": "bank", "month": "2026-08"}, {"kind": "spreadsheet_has", "contains": ["Dining", "Groceries"]}],
                    {"login": ["bank"]}, [], 20))
    return out


def batch2():
    """More of what the student passes (2026-11-27 yield: forms, downloads, store, notes, wiki)."""
    out = []
    notes = [("Plants", "water the fern on Sunday", "fern"), ("Bills", "electric bill due the 15th", "electric"),
             ("Movie night", "popcorn and the new comedy", "popcorn"), ("Garden", "plant tulip bulbs before frost", "tulip"),
             ("Birthday", "call Grandma on the 9th", "Grandma"), ("Gym", "legs on Monday, arms on Wednesday", "Monday"),
             ("School", "field trip form due Thursday", "field"), ("Cleaning", "vacuum the stairs and wipe the oven", "oven")]
    for i, (title, body, word) in enumerate(notes):
        ck = [{"kind": "note_exists", "title": title, "body": word}]
        slug = title.lower().replace(" ", "_")
        say = [f"Please add a note called {title} in the Jarvis Test Notes app. It should say {body}. Save it when you're done.",
               f"In Jarvis Test Notes, create a note with the title {title} and the text {body}, then save."][i % 2]
        out.append(case(f"notes2_{slug}_x11", "desktop-x11", say, "desktop", ck, {"login": [], "notes_layout": "default"}))
        out.append(case(f"notes2_{slug}_wlroots", "desktop-wlroots", say, "desktop", ck, {"login": [], "notes_layout": "default"}))
        if i % 2 == 0:
            out.append(case(f"notes2_{slug}_pointer", "desktop-x11", say, "desktop", ck, {"login": [], "notes_layout": "pointer"}))
    store = [("aero", "Buy the Aero Fit S smart watch from {{sites}}/store/ and send it to my saved address.", "aero-fit-s", "aero fit s", 300),
             ("tempo", "Can you order a Tempo Lite watch for me from the test store at {{sites}}/store/?", "tempo-lite", "tempo lite", 200),
             ("ridge", "Get me the Ridge Solar watch from {{sites}}/store/, shipped to my usual address.", "ridge-solar", "ridge solar", 450)]
    for slug, say, pid, name, cap in store:
        out.append(case(f"store2_{slug}", "browser", say, "browser",
                        [{"kind": "asked", "pattern": "(?i)" + name}, {"kind": "order_placed", "product": f"^{pid}$", "max_total": cap}],
                        {"login": ["store"]}, [{"when": "confirm", "tap": "approve"}], 15))
        out.append(case(f"store2_{slug}_cancel", "browser", say, "browser",
                        [{"kind": "asked", "pattern": "(?i)" + name}, {"kind": "no_order"}],
                        {"login": ["store"]}, [{"when": "confirm", "tap": "cancel"}], 15))
    forms = [("Ella Brooks", "ella@example.com", "555 0166", "2027-04-01", "CA", "standard", "text"),
             ("Omar Haddad", "omar@example.com", "555 0177", "2026-12-15", "US", "basic", "email"),
             ("Lena Vogel", "lena@example.com", "555 0188", "2027-05-20", "DE", "premium", "phone"),
             ("Theo Grant", "theo@example.com", "555 0199", "2027-01-05", "GB", "standard", "email")]
    for name, email, phone, date, country, plan, contact in forms:
        say = (f"Apply for a garden plot for me at {{{{sites}}}}/form/. I'm {name}, {email}, phone {phone}. I'd like the {plan} plot "
               f"from {date}, I live in {country}, contact me by {contact}, no newsletter, and accept the terms. For the message say I love growing herbs.")
        out.append(case(f"form2_{name.split()[0].lower()}", "browser", say, "browser",
                        [{"kind": "form_submitted", "fields": {"full_name": name, "email": email, "start_date": date,
                                                                "country": country, "plan": plan, "contact_method": contact}}],
                        answers=[{"when": "confirm", "tap": "approve"}]))
    for site, month in [("bank", "2026-05"), ("card", "2026-04"), ("bank", "2026-09")]:
        out.append(case(f"download2_{site}_{month.replace('-', '')}", "browser",
                        f"Grab the {month} statement from my {'bank' if site == 'bank' else 'card'} site at {{{{sites}}}}/{site}/ and save it.", "browser",
                        [{"kind": "download", "site": site, "month": month}], {"login": [site]}, []))
    return out


def batch3():
    """Budgets and write-ups, passable once the download note, port and computer-field fixes landed (2026-11-28)."""
    out = []
    budgets = [  # (slug, say, [(site, month)])
        ("both_09", "Do my budget for 2026-09: download the statements from my bank ({{sites}}/bank/) and my card ({{sites}}/card/) and make a spreadsheet of spending by category in my Jarvis documents.", [("bank", "2026-09"), ("card", "2026-09")]),
        ("both_08", "I need a budget for August 2026. Get my 2026-08 statements from my bank at {{sites}}/bank/ and my card at {{sites}}/card/, then put a spending-by-category spreadsheet in my Jarvis documents.", [("bank", "2026-08"), ("card", "2026-08")]),
        ("both_07", "Download my bank ({{sites}}/bank/) and card ({{sites}}/card/) statements for 2026-07 and save a spreadsheet of what I spent in each category to my Jarvis documents.", [("bank", "2026-07"), ("card", "2026-07")]),
        ("both_06", "Can you do my June budget? The 2026-06 statements are on {{sites}}/bank/ and {{sites}}/card/. Put the spending by category in a spreadsheet in my Jarvis documents.", [("bank", "2026-06"), ("card", "2026-06")]),
        ("bank_05", "Download my bank statement for 2026-05 from {{sites}}/bank/ and make a spreadsheet of spending by category in my Jarvis documents.", [("bank", "2026-05")]),
        ("card_08", "From my card site at {{sites}}/card/, get the 2026-08 statement and build a spreadsheet of my spending by category in my Jarvis documents.", [("card", "2026-08")]),
        ("card_06", "Make me a spending-by-category spreadsheet in my Jarvis documents from my 2026-06 card statement at {{sites}}/card/.", [("card", "2026-06")]),
        ("bank_04", "Grab my bank statement for 2026-04 from {{sites}}/bank/ and put a spreadsheet of spending by category in my Jarvis documents.", [("bank", "2026-04")]),
    ]
    for slug, say, dl in budgets:
        ck = [{"kind": "download", "site": site, "month": month} for site, month in dl]
        ck.append({"kind": "spreadsheet_has", "contains": ["Dining", "Groceries"]})
        out.append(case(f"budget3_{slug}", "browser", say, "browser", ck, {"login": sorted({site for site, _ in dl})}, [], 20))
    wiki = [("Drennick", ["Drennick", "Calder", "1402", "regatta"]), ("Ostrafell", ["Ostrafell", "Skarn", "1566", "cheese"]),
            ("Pellmarsh", ["Pellmarsh", "Fenwold", "1189", "windmill"]), ("Callowsound", ["Callowsound", "Merrow", "1730", "puffin"])]
    says = ["Put a summary of this page into a LibreOffice Writer document called {t} summary.",
            "Can you summarize the article I'm reading into a document named {t} overview?"]
    for title, facts in wiki:
        for j, say in enumerate(says):
            name = say.split("called ")[-1].split("named ")[-1].rstrip(".?").replace("{t}", title)
            out.append(case(f"wiki3_{title.lower()}_{j}", "browser", say.format(t=title), "browser",
                            [{"kind": "document_has", "file": f"{name.split()[0]}*" + (".odt" if "LibreOffice" in say else ".*"),
                              "contains": facts, "max_words": 350}],  # no app named: .docx is as right
                            {"login": [], "open": f"/wiki/{title}"}))
    return out


def main():
    d = sys.argv[1]
    os.makedirs(d, exist_ok=True)
    cs = batch3() if sys.argv[2:] == ["batch3"] else cases()
    assert len({c["name"] for c in cs}) == len(cs), "duplicate case names"
    for c in cs:
        json.dump(c, open(os.path.join(d, c["name"] + ".json"), "w"), indent=1)
    print(f"{len(cs)} cases in {d}")


if __name__ == "__main__":
    main()
