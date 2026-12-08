-- 0023：Office → PDF 只读派生件。
--
-- 源 Office 文件仍留在 work_versions.files（允许下载时）；预览运行时只暴露
-- 转换成功后的 PDF 派生 blob，避免浏览器解析 docx/xlsx/pptx。转换状态与源文件
-- 一对一，失败可重试；PDF 内容寻址到 blobs。

create table if not exists version_preview_derivatives (
    version_id  text not null references work_versions(id) on delete cascade,
    source_path text not null,
    format      text not null,
    status      text not null default 'pending',
    pdf_sha256  text,
    pdf_size    bigint,
    pages       integer,
    error_code  text,
    attempts    integer not null default 0,
    created_at  timestamptz not null default now(),
    updated_at  timestamptz not null default now(),
    primary key (version_id, source_path),
    constraint version_preview_derivatives_status_check check (status in ('pending', 'ready', 'failed', 'unsupported')),
    constraint version_preview_derivatives_format_check check (format in ('docx', 'xlsx', 'pptx'))
);

create index if not exists version_preview_derivatives_pending_idx
    on version_preview_derivatives (updated_at) where status = 'pending';
