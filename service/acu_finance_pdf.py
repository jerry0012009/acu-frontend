"""Render the ACU finance report from a masked, aggregated snapshot on stdin."""

import html
import json
import sys
from decimal import Decimal, ROUND_HALF_UP

from reportlab.lib import colors
from reportlab.lib.enums import TA_RIGHT
from reportlab.lib.pagesizes import A4, landscape
from reportlab.lib.styles import ParagraphStyle
from reportlab.pdfbase import pdfmetrics
from reportlab.pdfbase.ttfonts import TTFont
from reportlab.platypus import (
    BaseDocTemplate, Frame, PageBreak, PageTemplate, Paragraph, Spacer, Table, TableStyle,
)

FONT = "CJK"
INK = colors.HexColor("#202D2B")
MUTED = colors.HexColor("#5D6968")
GREEN = colors.HexColor("#14745A")
RULE = colors.HexColor("#DAE3DF")
WIDTH, HEIGHT = landscape(A4)
BODY = WIDTH - 72
SCOPES = {"all": "全部用户", "enabled": "剔除已禁用用户", "consumed": "有历史累计消耗用户"}

STYLES = {
    "title": ParagraphStyle("title", fontName=FONT, fontSize=24, leading=32, textColor=INK),
    "section": ParagraphStyle("section", fontName=FONT, fontSize=14, leading=20, textColor=INK),
    "sub": ParagraphStyle("sub", fontName=FONT, fontSize=10, leading=16, textColor=MUTED),
    "metric": ParagraphStyle("metric", fontName=FONT, fontSize=19, leading=25, textColor=GREEN),
    "cell": ParagraphStyle("cell", fontName=FONT, fontSize=8, leading=11, textColor=INK, wordWrap="CJK"),
    "number": ParagraphStyle("number", fontName=FONT, fontSize=9, leading=12, alignment=TA_RIGHT, textColor=INK),
    "header": ParagraphStyle("header", fontName=FONT, fontSize=8.5, leading=12, textColor=colors.white),
}


def p(text, style="cell"):
    return Paragraph(html.escape(str(text)), STYLES[style])


def money(value):
    return f"{Decimal(value).quantize(Decimal('0.01'), rounding=ROUND_HALF_UP):,.2f}"


def ratio(numerator, denominator):
    if denominator <= 0:
        return "—"
    percent = (100 * numerator / denominator).quantize(Decimal("0.01"), rounding=ROUND_HALF_UP)
    return f"{percent:.2f}%"


def table(headers, rows, widths, numeric_columns=0):
    body = [[p(item, "header") for item in headers]]
    for row in rows:
        numeric_start = len(headers) - numeric_columns
        body.append([p(item, "number" if i >= numeric_start else "cell") for i, item in enumerate(row)])
    result = Table(body, colWidths=widths, repeatRows=1, hAlign="LEFT")
    result.setStyle(TableStyle([
        ("BACKGROUND", (0, 0), (-1, 0), INK),
        ("ROWBACKGROUNDS", (0, 1), (-1, -1), [colors.white, colors.HexColor("#F3F6F4")]),
        ("VALIGN", (0, 0), (-1, -1), "MIDDLE"),
        ("LEFTPADDING", (0, 0), (-1, -1), 7),
        ("RIGHTPADDING", (0, 0), (-1, -1), 7),
        ("TOPPADDING", (0, 0), (-1, -1), 6),
        ("BOTTOMPADDING", (0, 0), (-1, -1), 6),
        ("LINEBELOW", (0, 1), (-1, -1), 0.25, colors.HexColor("#E2E8E4")),
    ]))
    return result


def render(data, output):
    pdfmetrics.registerFont(TTFont(FONT, "/usr/share/fonts/truetype/wqy/wqy-zenhei.ttc", subfontIndex=0))
    variant = SCOPES[data["scope"]]
    snapshot = data["snapshot"] + " UTC+8"
    accounts = data["accounts"]
    source_total = data["total"]
    revenue, cost = Decimal(source_total["revenue"]), Decimal(source_total["cost"])

    def frame(canvas, doc):
        canvas.setStrokeColor(RULE)
        canvas.line(36, 39, WIDTH - 36, 39)
        canvas.setFont(FONT, 8)
        canvas.setFillColor(MUTED)
        canvas.drawString(36, 25, "ACU | 用户财务报表 | 内部资料")
        canvas.drawRightString(WIDTH - 36, 25, f"{variant}  /  第 {doc.page} 页")
        if doc.page > 1:
            canvas.setFont(FONT, 10)
            canvas.drawString(36, HEIGHT - 28, f"ACU 用户财务报表 · {variant}")
            canvas.setFont(FONT, 8)
            canvas.drawRightString(WIDTH - 36, HEIGHT - 28, snapshot)

    doc = BaseDocTemplate(
        output, pagesize=(WIDTH, HEIGHT), leftMargin=36, rightMargin=36,
        topMargin=44, bottomMargin=50, title=f"ACU 用户财务报表 - {variant}", author="ACU", pageCompression=1,
    )
    doc.addPageTemplates(PageTemplate(
        id="finance", onPage=frame,
        frames=[Frame(36, 50, BODY, HEIGHT - 94, leftPadding=0, rightPadding=0, topPadding=0, bottomPadding=0)],
    ))
    summaries = [
        ("账号数量", f"{len(accounts):,}"),
        ("累计充值合计", money(sum(Decimal(x["credit"]) for x in accounts))),
        ("当前余额合计", money(sum(Decimal(x["balance"]) for x in accounts))),
        ("累计消耗合计", money(sum(Decimal(x["consumed"]) for x in accounts))),
    ]
    summary = Table([
        [p(label, "sub") for label, _ in summaries],
        [p(value, "metric") for _, value in summaries],
    ], colWidths=[BODY / 4] * 4)
    summary.setStyle(TableStyle([
        ("LEFTPADDING", (0, 0), (-1, -1), 0),
        ("BOTTOMPADDING", (0, -1), (-1, -1), 12),
        ("LINEBELOW", (0, -1), (-1, -1), 0.7, RULE),
    ]))
    story = [
        p("ACU 用户财务报表", "title"),
        p(f"{variant}  |  数据快照 {snapshot}  |  金额单位 CNY", "sub"),
        Spacer(1, 13), summary, Spacer(1, 12),
        table(
            ["用户名", "邮箱（脱敏）", "状态 / 角色", "注册日期", "累计充值", "累计消耗", "当前余额"],
            [
                [u["username"], u["email"], f'{u["status"]} / {u["role"]}', u["registered"],
                 money(u["credit"]), money(u["consumed"]), money(u["balance"])]
                for u in accounts
            ],
            [180, 156, 91, 70, 123, 75, BODY - 695], 3,
        ),
        PageBreak(), p("调用毛利简表", "section"),
    ]
    span = "全部历史"
    if data["start"] or data["end"]:
        span = f'{data["start"] or "最早记录"} 至 {data["end"] or "数据快照"}'
    story.extend([
        p(f"调用统计范围 {span}（UTC+8）", "sub"),
        table(
            ["用户收费（元）", "上游成本（元）", "估算毛利率"],
            [[money(revenue), money(cost), ratio(revenue - cost, revenue) if data["has_cost"] else "—"]],
            [BODY / 3] * 3, 3,
        ),
        Spacer(1, 8),
    ])
    if data["has_fallback"]:
        story.append(p("少量缺乏可比用量及成本记录的调用仅计收费。", "sub"))
    story.extend([
        p("主要模型成本", "section"),
        table(
            ["模型", "收费（元）", "成本（元）", "成本占比"],
            [[m["model"], money(m["revenue"]), money(m["cost"]), ratio(Decimal(m["cost"]), cost)]
             for m in (data["models"] or [])[:10]],
            [BODY - 320, 110, 110, 100], 3,
        ),
        Spacer(1, 10), p("标签分组", "section"),
        table(
            ["标签", "账号", "累计充值", "累计消耗", "当前余额"],
            [[g["label"] or "未分组", f'{g["count"]:,}', money(g["Credit"]), money(g["Consumed"]), money(g["Balance"])]
             for g in (data["labels"] or [])],
            [BODY - 424, 76, 116, 116, 116], 4,
        ),
    ])
    doc.build(story)


if __name__ == "__main__":
    render(json.load(sys.stdin), sys.stdout.buffer)
