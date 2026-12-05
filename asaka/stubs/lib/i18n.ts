import { useCallback, useEffect, useState } from 'react';

export type Lang = string;

const STORAGE_KEY = 'asaka_lang';
const I18N_EVENT = 'asaka:i18n-updated';

const RTL_LOCALES = new Set(['ar', 'he', 'fa', 'ur']);

export function isRTLLocale(locale: string): boolean {
    return RTL_LOCALES.has(locale.toLowerCase().split('-')[0]);
}

export type PanelI18nConfig = {
    locale?: string;
    available_locales?: string[];
    translations?: Record<string, Record<string, string>>;
    label_translations?: Record<string, Record<string, string>>;
};

let customMessages: Record<string, Record<string, string>> = {};
let customLabels: Record<string, Record<string, string>> = {};
let panelDefaultLocale = 'en';
let panelAvailableLocales: string[] = ['en', 'ja'];

export function registerPanelI18n(cfg?: PanelI18nConfig | null) {
    if (!cfg) return;
    if (cfg.locale) {
        panelDefaultLocale = cfg.locale.toLowerCase();
    }
    if (Array.isArray(cfg.available_locales) && cfg.available_locales.length > 0) {
        panelAvailableLocales = cfg.available_locales.map((l) => l.toLowerCase());
    }
    if (cfg.translations) {
        customMessages = cfg.translations;
    }
    if (cfg.label_translations) {
        customLabels = cfg.label_translations;
    }
    if (typeof window !== 'undefined') {
        window.dispatchEvent(new CustomEvent(I18N_EVENT));
    }
}

const MESSAGES: Record<string, Record<string, string>> = {
    en: {
        errorTitle403: 'Not allowed',
        errorTitle404: 'Page not found',
        errorTitle419: 'Page expired',
        errorTitle429: 'Too many requests',
        errorTitle500: 'Something went wrong',
        errorTitleOther: 'Something went wrong',
        errorBack: 'Go back',
        errorReload: 'Reload',
        overview: 'Overview',
        dashboard: 'Dashboard',
        searchTrigger: 'Search',
        searchPlaceholder: 'Search orders, customers, line items...',
        searchHint: 'Type to search across all resources in PostgreSQL.',
        searchEmpty: 'No matching records found.',
        searchSearching: 'Searching...',
        searchFooterMove: 'to navigate',
        searchFooterSelect: 'to open',
        searchFooterClose: 'to close',
        exportMenu: 'Export',
        exportAsync: 'Async CSV',
        exportCsv: 'Export CSV',
        exportPdf: 'PDF',
        recordPdf: 'PDF',
        importCsv: 'Import CSV',
        importCsvTitle: 'Import {label} from CSV',
        importCsvSubtitle: 'Upload a .csv file or paste CSV rows below (up to 200 rows per import).',
        importCsvFileLabel: 'Upload CSV file',
        uploadTooLarge: 'The file is too large to upload.',
        bellTitle: 'Notifications',
        bellUnread: ':count unread',
        bellMarkAllRead: 'Mark all read',
        bellMarkRead: 'Mark read',
        bellDelete: 'Delete',
        bellClose: 'Close',
        bellLoading: 'Loading…',
        bellEmpty: 'No notifications yet',
        importCsvPasteLabel: 'Or paste CSV text',
        importCsvPastePlaceholder: 'Paste CSV with header row...',
        importCsvSampleLabel: 'Sample CSV for {label}',
        importCsvUseSample: 'Use sample',
        importCsvSubmit: 'Import Rows',
        importing: 'Importing...',
        from: 'From',
        to: 'To',
        min: 'Min',
        max: 'Max',
        clearFilters: 'Clear',
        summaryTotal: 'Filtered Total',
        summaryAvg: 'Filtered Avg',
        newRecord: 'New {label}',
        editRecord: 'Edit {label} #{id}',
        rowsCount: '{count} rows',
        liveSearchPlaceholder: 'Live search 10,000 rows...',
        filterAll: '{label}: All',
        deleteSelected: 'Delete {count} selected',
        actions: 'Actions',
        noMatchingRecords: 'No matching records found.',
        showingPagination: 'Showing {shown} of {total} rows (Page {page} / {lastPage})',
        showingSimplePagination: 'Showing {shown} rows (Page {page})',
        showingCursorPagination: 'Showing {shown} rows (Cursor pagination)',
        prev: 'Prev',
        next: 'Next',
        cancel: 'Cancel',
        saveChanges: 'Save Changes',
        saving: 'Saving...',
        close: 'Close',
        details: 'Details',
        edit: 'Edit',
        delete: 'Delete',
        confirmDelete: 'Delete {label} #{id}?',
        confirmBulkDelete: 'Delete {count} selected record(s)?',
        selectPlaceholder: 'Select {label}...',
        loadingRelated: 'Loading related records...',
        showingRelated: 'Showing {shown} of {total} newest records',
        loading: 'Loading...',
        noRelatedRecords: 'No related records found.',
        statusBreakdown: 'Order Status Breakdown',
        statusBreakdownSub: 'Distribution of orders & pipeline value by status',
        topCustomers: 'Top Customers by Revenue',
        topCustomersSub: 'Highest-grossing B2B accounts (excluding cancelled)',
        recentOrders: 'Recent Orders',
        recentOrdersSub: 'Newest 8 orders joined live with customers',
        viewAllOrders: 'View all orders',
        ordersCount: '{count} orders',
        ofTotal: '{pct}% of total',
        switchLight: 'Switch to light mode',
        switchDark: 'Switch to dark mode',
        builtInAsaka: 'Built in Asaka, Japan',
        asakaAdminPanel: 'Asaka Admin Panel',
        clickBadgeHint: 'Click to cycle status inline (optimistic React + Go PATCH)',
        clickAmountHint: 'Click to edit amount inline',
        clickFieldHint: 'Click to edit {label} inline',
        totalOrders: 'Total Orders',
        searchOptionsPlaceholder: 'Search options...',
        noMatches: 'No matches',
        addItem: 'Add item',
        moveUp: 'Move up',
        moveDown: 'Move down',
        kanbanBoard: 'Kanban Board',
        kanbanSubtitle: 'Drag a card to another column to change the order status.',
        kanbanShowing: 'Showing {loaded} of {total} orders',
        removeItem: 'Remove',
        repeaterEmpty: 'No items added yet.',
        repeaterSubtotal: 'Subtotal',
        repeaterTotal: 'Total',
        sysEmpty: 'Nothing to show.',
        sysBack: 'Back',
        sysSteps: 'Steps',
        sysActionFailed: 'The action failed.',
    },
    ja: {
        errorTitle403: 'アクセスできません',
        errorTitle404: 'ページが見つかりません',
        errorTitle419: 'ページの有効期限が切れました',
        errorTitle429: 'リクエストが多すぎます',
        errorTitle500: 'エラーが発生しました',
        errorTitleOther: 'エラーが発生しました',
        errorBack: '戻る',
        errorReload: '再読み込み',
        overview: '概要',
        dashboard: 'ダッシュボード',
        searchTrigger: '検索',
        searchPlaceholder: '受注番号・顧客名・品目などを検索...',
        searchHint: 'キーワードを入力して PostgreSQL 全体を横断検索します。',
        searchEmpty: '該当するレコードが見つかりません。',
        searchSearching: '検索中...',
        searchFooterMove: '移動',
        searchFooterSelect: '開く',
        searchFooterClose: '閉じる',
        exportMenu: 'エクスポート',
        exportAsync: '非同期 CSV',
        exportCsv: 'CSV 出力',
        exportPdf: 'PDF出力',
        recordPdf: 'PDF',
        importCsv: 'CSV 取込',
        importCsvTitle: '{label}を CSV から一括取込',
        importCsvSubtitle: '.csv ファイルをアップロードするか、下に CSV テキストを貼り付けてください（1回あたり最大200件）。',
        importCsvFileLabel: 'CSV ファイルをアップロード',
        uploadTooLarge: 'ファイルが大きすぎてアップロードできません。',
        bellTitle: '通知',
        bellUnread: '未読 :count 件',
        bellMarkAllRead: 'すべて既読にする',
        bellMarkRead: '既読にする',
        bellDelete: '削除',
        bellClose: '閉じる',
        bellLoading: '読み込み中…',
        bellEmpty: '通知はまだありません',
        importCsvPasteLabel: 'または CSV テキストを貼り付け',
        importCsvPastePlaceholder: 'ヘッダー行を含む CSV を貼り付け...',
        importCsvSampleLabel: '{label}のサンプル CSV',
        importCsvUseSample: 'サンプルを入力',
        importCsvSubmit: 'インポート実行',
        importing: '取込中...',
        from: '開始日',
        to: '終了日',
        min: '最小',
        max: '最大',
        clearFilters: 'クリア',
        summaryTotal: '絞り込み合計',
        summaryAvg: '絞り込み平均',
        newRecord: '{label}を新規作成',
        editRecord: '{label} #{id} を編集',
        rowsCount: '{count} 件',
        liveSearchPlaceholder: '10,000 件をリアルタイム検索...',
        filterAll: '{label}: すべて',
        deleteSelected: '選択した {count} 件を削除',
        actions: '操作',
        noMatchingRecords: '該当するレコードがありません。',
        showingPagination: '{total} 件中 {shown} 件を表示（{page} / {lastPage} ページ）',
        showingSimplePagination: '{shown} 件を表示（{page} ページ）',
        showingCursorPagination: '{shown} 件を表示（カーソルページネーション）',
        prev: '前へ',
        next: '次へ',
        cancel: 'キャンセル',
        saveChanges: '変更を保存',
        saving: '保存中...',
        close: '閉じる',
        details: '詳細',
        edit: '編集',
        delete: '削除',
        confirmDelete: '{label} #{id} を削除しますか？',
        confirmBulkDelete: '選択した {count} 件を削除しますか？',
        selectPlaceholder: '{label}を選択...',
        loadingRelated: '関連レコードを読み込み中...',
        showingRelated: '最新 {total} 件中 {shown} 件を表示',
        loading: '読み込み中...',
        noRelatedRecords: '関連レコードはありません。',
        statusBreakdown: 'ステータス別内訳',
        statusBreakdownSub: '受注件数とパイプライン金額のステータス分布',
        topCustomers: '売上トップ顧客',
        topCustomersSub: 'キャンセルを除く上位 6 社の累計受注額',
        recentOrders: '最近の受注',
        recentOrdersSub: '顧客テーブルと結合した最新 8 件の受注',
        viewAllOrders: 'すべての受注を見る',
        ordersCount: '{count} 件',
        ofTotal: '全体の {pct}%',
        switchLight: 'ライトモードに切替',
        switchDark: 'ダークモードに切替',
        builtInAsaka: 'Built in Asaka, Japan',
        asakaAdminPanel: 'Asaka 管理パネル',
        clickBadgeHint: 'クリックでステータスをインライン切替（楽観更新 + Go PATCH）',
        clickAmountHint: 'クリックで金額をインライン編集',
        clickFieldHint: 'クリックで{label}をインライン編集',
        totalOrders: '総受注数',
        searchOptionsPlaceholder: '選択肢を検索...',
        noMatches: '一致する項目がありません',
        addItem: '項目を追加',
        moveUp: '上へ移動',
        moveDown: '下へ移動',
        kanbanBoard: 'かんばんボード',
        kanbanSubtitle: 'カードを別の列へドラッグすると、受注ステータスが変わります。',
        kanbanShowing: '{total} 件中 {loaded} 件を表示',
        removeItem: '削除',
        repeaterEmpty: '項目がまだ追加されていません。',
        repeaterSubtotal: '小計',
        repeaterTotal: '合計',
        sysEmpty: '表示するものはありません。',
        sysBack: '戻る',
        sysSteps: 'ステップ',
        sysActionFailed: '操作に失敗しました。',
        'sys:Workflows': 'ワークフロー',
        'sys:Failed jobs': '失敗したジョブ',
        'sys:Feature flags': 'フィーチャーフラグ',
        'sys:Workflow run': 'ワークフローの実行',
        'sys:Failed job': '失敗したジョブ',
        'sys:Pending': '保留中',
        'sys:Running': '実行中',
        'sys:Waiting': '待機中',
        'sys:Completed': '完了',
        'sys:Failed': '失敗',
        'sys:Cancelled': 'キャンセル済み',
        'sys:All': 'すべて',
        'sys:Status': 'ステータス',
        'sys:Error': 'エラー',
        'sys:Retry': '再試行',
        'sys:Forget': '削除',
        'sys:Cancel': 'キャンセル',
        'sys:Workflow': 'ワークフロー',
        'sys:Started': '開始',
        'sys:Finished': '終了',
        'sys:Job': 'ジョブ',
        'sys:Connection': '接続',
        'sys:Queue': 'キュー',
        'sys:Scope': '対象',
        'sys:Value': '値',
        'sys:Feature': 'フィーチャー',
        'sys:Global': '全体',
        'sys:Scoped': '対象ごと',
        'sys:ID': 'ID',
        'sys:Payload': 'ペイロード',
        'sys:Output': '出力',
        'sys:Kind': '種類',
        'sys:Step': 'ステップ',
        'sys:Tries': '試行回数',
        'sys:Set value': '値を設定',
        'sys:Turn on': 'オンにする',
        'sys:Turn off': 'オフにする',
        'sys:Failed at': '失敗した時刻',
        'sys:Wakes at': '再開する時刻',
        'sys:Not decided': '未決定',
        'sys:on': 'オン',
        'sys:off': 'オフ',
        'sys:The newest 100 runs of the workflows.': 'ワークフローの実行を新しい順に 100 件まで表示します。',
        'sys:The newest 100 jobs that failed for good.': '完全に失敗したジョブを新しい順に 100 件まで表示します。',
        'sys:Application-wide features can be changed here. Features of a user or a team are listed only.': 'アプリ全体のフィーチャーはここで切り替えられます。ユーザーやチーム単位のフィーチャーは一覧のみです。',
        'sys:Failed jobs are not kept: the queue discards them.': '失敗したジョブは保存されません（キューが破棄する設定です）。',
        'sys:Cancel this run?': 'この実行をキャンセルしますか？',
        'sys:Retry this run from the step that failed?': '失敗したステップからこの実行をやり直しますか？',
        'sys:Put this job back on its queue?': 'このジョブをキューに戻しますか？',
        'sys:Delete this failed job?': 'この失敗したジョブを削除しますか？',
        'sys:Turn on this feature for everyone?': 'このフィーチャーを全員に対してオンにしますか？',
        'sys:Turn off this feature for everyone?': 'このフィーチャーを全員に対してオフにしますか？',
        'sys:Value as JSON, such as 10 or true': 'JSON で値を入力（例：10 または true）',
        'sys:You are not allowed to do this.': 'この操作は許可されていません。',
    },
    ar: {
        errorTitle403: 'غير مسموح',
        errorTitle404: 'الصفحة غير موجودة',
        errorTitle419: 'انتهت صلاحية الصفحة',
        errorTitle429: 'طلبات كثيرة جدًا',
        errorTitle500: 'حدث خطأ ما',
        errorTitleOther: 'حدث خطأ ما',
        errorBack: 'رجوع',
        errorReload: 'إعادة التحميل',
        overview: 'نظرة عامة',
        dashboard: 'لوحة التحكم',
        searchTrigger: 'بحث',
        searchPlaceholder: 'ابحث في الطلبات والعملاء والبنود...',
        searchHint: 'اكتب للبحث عبر جميع الموارد.',
        searchEmpty: 'لم يتم العثور على سجلات مطابقة.',
        searchSearching: 'جارٍ البحث...',
        searchFooterMove: 'للتنقل',
        searchFooterSelect: 'للفتح',
        searchFooterClose: 'للإغلاق',
        exportMenu: 'تصدير',
        exportAsync: 'CSV في الخلفية',
        exportCsv: 'تصدير CSV',
        exportPdf: 'PDF',
        recordPdf: 'PDF',
        importCsv: 'استيراد CSV',
        importCsvTitle: 'استيراد {label} من ملف CSV',
        importCsvSubtitle: 'ارفع ملف .csv أو الصق نص CSV أدناه.',
        importCsvFileLabel: 'رفع ملف CSV',
        uploadTooLarge: 'الملف كبير جدًا للرفع.',
        bellTitle: 'الإشعارات',
        bellUnread: ':count غير مقروءة',
        bellMarkAllRead: 'تعليم الكل كمقروء',
        bellMarkRead: 'تعليم كمقروء',
        bellDelete: 'حذف',
        bellClose: 'إغلاق',
        bellLoading: 'جارٍ التحميل…',
        bellEmpty: 'لا توجد إشعارات بعد',
        importCsvPasteLabel: 'أو الصق نص CSV',
        importCsvPastePlaceholder: 'الصق CSV مع صف العناوين...',
        importCsvSampleLabel: 'نموذج CSV لـ {label}',
        importCsvUseSample: 'استخدام النموذج',
        importCsvSubmit: 'استيراد الصفوف',
        importing: 'جارٍ الاستيراد...',
        from: 'من',
        to: 'إلى',
        min: 'الأدنى',
        max: 'الأعلى',
        clearFilters: 'مسح',
        summaryTotal: 'إجمالي المصفّى',
        summaryAvg: 'متوسط المصفّى',
        newRecord: 'إضافة {label}',
        editRecord: 'تعديل {label} #{id}',
        rowsCount: '{count} صف',
        liveSearchPlaceholder: 'بحث فوري...',
        filterAll: '{label}: الكل',
        deleteSelected: 'حذف {count} محدد',
        actions: 'إجراءات',
        noMatchingRecords: 'لا توجد سجلات مطابقة.',
        showingPagination: 'عرض {shown} من {total} صف (صفحة {page} / {lastPage})',
        showingSimplePagination: 'عرض {shown} صف (صفحة {page})',
        showingCursorPagination: 'عرض {shown} صف (ترقيم المؤشر)',
        prev: 'السابق',
        next: 'التالي',
        cancel: 'إلغاء',
        saveChanges: 'حفظ التغييرات',
        saving: 'جارٍ الحفظ...',
        close: 'إغلاق',
        details: 'التفاصيل',
        edit: 'تعديل',
        delete: 'حذف',
        confirmDelete: 'هل تريد حذف {label} #{id}؟',
        confirmBulkDelete: 'هل تريد حذف {count} سجل(سجلات)؟',
        selectPlaceholder: 'اختر {label}...',
        loadingRelated: 'جارٍ تحميل السجلات المرتبطة...',
        showingRelated: 'عرض {shown} من أحدث {total} سجل',
        loading: 'جارٍ التحميل...',
        noRelatedRecords: 'لا توجد سجلات مرتبطة.',
        statusBreakdown: 'توزيع حالات الطلبات',
        statusBreakdownSub: 'توزيع الطلبات وقيمة المبيعات حسب الحالة',
        topCustomers: 'أفضل العملاء حسب الإيرادات',
        topCustomersSub: 'أعلى الحسابات إيراداً (باستثناء الملغاة)',
        recentOrders: 'أحدث الطلبات',
        recentOrdersSub: 'أحدث 8 طلبات مرتبطة بالعملاء',
        viewAllOrders: 'عرض جميع الطلبات',
        ordersCount: '{count} طلب',
        ofTotal: '{pct}% من الإجمالي',
        switchLight: 'التبديل إلى الوضع الفاتح',
        switchDark: 'التبديل إلى الوضع الداكن',
        builtInAsaka: 'Built in Asaka, Japan',
        asakaAdminPanel: 'لوحة تحكم Asaka',
        clickBadgeHint: 'انقر لتغيير الحالة مباشرة',
        clickAmountHint: 'انقر لتعديل المبلغ مباشرة',
        clickFieldHint: 'انقر لتعديل {label} مباشرة',
        totalOrders: 'إجمالي الطلبات',
        searchOptionsPlaceholder: 'ابحث في الخيارات...',
        noMatches: 'لا توجد نتائج',
        addItem: 'إضافة عنصر',
        moveUp: 'نقل لأعلى',
        moveDown: 'نقل لأسفل',
        kanbanBoard: 'لوحة كانبان',
        kanbanSubtitle: 'اسحب البطاقة إلى عمود آخر لتغيير حالة الطلب.',
        kanbanShowing: 'عرض {loaded} من {total} طلب',
        removeItem: 'إزالة',
        repeaterEmpty: 'لم تتم إضافة عناصر بعد.',
        repeaterSubtotal: 'المجموع الفرعي',
        repeaterTotal: 'الإجمالي',
        sysEmpty: 'لا يوجد شيء للعرض.',
        sysBack: 'رجوع',
        sysSteps: 'الخطوات',
        sysActionFailed: 'فشلت العملية.',
        'sys:Workflows': 'سير العمل',
        'sys:Failed jobs': 'المهام الفاشلة',
        'sys:Feature flags': 'أعلام الميزات',
        'sys:Workflow run': 'تشغيل سير العمل',
        'sys:Failed job': 'مهمة فاشلة',
        'sys:Pending': 'قيد الانتظار',
        'sys:Running': 'قيد التشغيل',
        'sys:Waiting': 'في الانتظار',
        'sys:Completed': 'مكتمل',
        'sys:Failed': 'فشل',
        'sys:Cancelled': 'ملغي',
        'sys:All': 'الكل',
        'sys:Status': 'الحالة',
        'sys:Error': 'خطأ',
        'sys:Retry': 'إعادة المحاولة',
        'sys:Forget': 'حذف',
        'sys:Cancel': 'إلغاء',
        'sys:Workflow': 'سير العمل',
        'sys:Started': 'بدأ',
        'sys:Finished': 'انتهى',
        'sys:Job': 'المهمة',
        'sys:Connection': 'الاتصال',
        'sys:Queue': 'الطابور',
        'sys:Scope': 'النطاق',
        'sys:Value': 'القيمة',
        'sys:Feature': 'الميزة',
        'sys:Global': 'عام',
        'sys:Scoped': 'حسب النطاق',
        'sys:ID': 'المعرّف',
        'sys:Payload': 'الحمولة',
        'sys:Output': 'المخرجات',
        'sys:Kind': 'النوع',
        'sys:Step': 'الخطوة',
        'sys:Tries': 'المحاولات',
        'sys:Set value': 'تعيين القيمة',
        'sys:Turn on': 'تشغيل',
        'sys:Turn off': 'إيقاف',
        'sys:Failed at': 'وقت الفشل',
        'sys:Wakes at': 'يستأنف في',
        'sys:Not decided': 'لم يُحدد بعد',
        'sys:on': 'مفعّل',
        'sys:off': 'معطّل',
        'sys:The newest 100 runs of the workflows.': 'أحدث 100 تشغيل لسير العمل.',
        'sys:The newest 100 jobs that failed for good.': 'أحدث 100 مهمة فشلت نهائيًا.',
        'sys:Application-wide features can be changed here. Features of a user or a team are listed only.': 'يمكن تغيير الميزات على مستوى التطبيق هنا. ميزات المستخدم أو الفريق للعرض فقط.',
        'sys:Failed jobs are not kept: the queue discards them.': 'لا يتم حفظ المهام الفاشلة: الطابور يتجاهلها.',
        'sys:Cancel this run?': 'هل تريد إلغاء هذا التشغيل؟',
        'sys:Retry this run from the step that failed?': 'هل تريد إعادة هذا التشغيل من الخطوة التي فشلت؟',
        'sys:Put this job back on its queue?': 'هل تريد إعادة هذه المهمة إلى الطابور؟',
        'sys:Delete this failed job?': 'هل تريد حذف هذه المهمة الفاشلة؟',
        'sys:Turn on this feature for everyone?': 'هل تريد تشغيل هذه الميزة للجميع؟',
        'sys:Turn off this feature for everyone?': 'هل تريد إيقاف هذه الميزة للجميع؟',
        'sys:Value as JSON, such as 10 or true': 'القيمة بصيغة JSON، مثل 10 أو true',
        'sys:You are not allowed to do this.': 'هذه العملية غير مسموح بها.',
    },
};

const AR_LABELS: Record<string, string> = {
    Orders: 'الطلبات',
    Order: 'طلب',
    Customers: 'العملاء',
    Customer: 'عميل',
    'Sales & Operations': 'المبيعات والعمليات',
    Directory: 'الدليل',
    Navigation: 'التنقل',
    System: 'النظام',
    Status: 'الحالة',
    Amount: 'المبلغ',
    'Due Date': 'تاريخ الاستحقاق',
    Pending: 'قيد الانتظار',
    Processing: 'قيد المعالجة',
    Shipped: 'تم الشحن',
    Completed: 'مكتمل',
    Cancelled: 'ملغي',
    'Activity Logs': 'سجل النشاط',
    Workflows: 'سير العمل',
    'Failed jobs': 'المهام الفاشلة',
    'Feature flags': 'أعلام الميزات',
};

const JA_LABELS: Record<string, string> = {
    Orders: '受注一覧',
    Order: '受注',
    Customers: '顧客一覧',
    Customer: '顧客',
    'Sales & Operations': '営業・オペレーション',
    Directory: 'ディレクトリ',
    Navigation: 'ナビゲーション',
    'Total Pipeline Value': 'パイプライン総額',
    'Active Orders': '有効な受注数',
    'Enterprise Customers': 'エンタープライズ顧客',
    'Avg Order Value': '平均受注単価',
    'In Progress': '対応中',
    'Total Customers': '総顧客数',
    'Enterprise Accounts': 'エンタープライズ契約',
    'Lifetime Revenue': '累計売上',
    'Excluding cancelled': 'キャンセルを除く',
    'Pending & processing': '保留・処理中',
    'Live PostgreSQL aggregate': 'PostgreSQL リアルタイム集計',
    'Active B2B accounts': '稼働中 B2B アカウント',
    'Priority SLA tier': '優先 SLA ランク',
    'Across all accounts': '全アカウント合計',
    'Across active orders': '有効受注の平均額',
    Pending: '保留中',
    Processing: '処理中',
    Shipped: '発送済',
    Completed: '完了',
    Cancelled: 'キャンセル',
    Enterprise: 'エンタープライズ',
    Standard: 'スタンダード',
    'New Lead': '新規リード',
    'Order #': '受注番号',
    'Line Item': '品目',
    Status: 'ステータス',
    Amount: '金額',
    'Due Date': '納期',
    Company: '会社名',
    Contact: '担当者',
    Email: 'メール',
    Tier: 'ランク',
    'Lifetime Value': '累計売上',
    'Order Number': '受注番号',
    'Amount (USD)': '金額 (USD)',
    'Delivery Notes': '配送メモ',
    'Company Name': '会社名',
    'Contact Person': '担当者名',
    'Email Address': 'メールアドレス',
    'Customer Tier': '顧客ランク',
    'Lifetime Value (USD)': '累計売上 (USD)',
    'Account Notes': 'アカウントメモ',
    'Order Information': '受注情報',
    'Order Details': '受注詳細',
    Pricing: '金額設定',
    'Delivery & Notes': '配送・メモ',
    'Schedule & Notes': 'スケジュール・メモ',
    'Account Details': 'アカウント詳細',
    'Billing & Notes': '請求・メモ',
    'Related Orders': '関連受注',
    'Activity Logs': '操作ログ',
    'Activity Log': '操作ログ',
    System: 'システム',
    Resource: 'リソース',
    'Record ID': 'レコード ID',
    Action: '操作',
    Summary: '内容',
    Timestamp: '日時',
    Created: '作成',
    Updated: '更新',
    'Inline Updated': 'インライン更新',
    Deleted: '削除',
    'Bulk Deleted': '一括削除',
    'CSV Import': 'CSV 取込',
    'Mark Shipped': '発送済にする',
    'Mark Completed': '完了にする',
    'Mark this order as shipped?': 'この受注を「発送済」に更新しますか？',
    'Mark selected orders as completed?': '選択した受注を「完了」に更新しますか？',
    'Line Items': '明細',
    'Order Line Items': '受注明細',
    'Add Line Item': '明細を追加',
    'Add item': '項目を追加',
    SKU: 'SKU',
    'Item Name': '品目名',
    Qty: '数量',
    'Unit Price ($)': '単価 ($)',
    Workflows: 'ワークフロー',
    'Failed jobs': '失敗したジョブ',
    'Feature flags': 'フィーチャーフラグ',
};

function readInitialLang(): Lang {
    if (typeof window === 'undefined') return panelDefaultLocale;
    try {
        const stored = window.localStorage.getItem(STORAGE_KEY);
        if (stored && stored.trim() !== '') {
            return stored.trim().toLowerCase();
        }
    } catch {
        // ignore storage errors
    }
    return panelDefaultLocale;
}

export function useI18n() {
    const [lang, setLangState] = useState<Lang>(readInitialLang);
    const [, setVersion] = useState(0);

    const setLang = useCallback((next: Lang) => {
        const normalized = next.trim().toLowerCase();
        setLangState(normalized);
        if (typeof document !== 'undefined') {
            document.documentElement.lang = normalized;
        }
        try {
            window.localStorage.setItem(STORAGE_KEY, normalized);
        } catch {
            // ignore storage errors
        }
        window.dispatchEvent(new CustomEvent(I18N_EVENT, { detail: normalized }));
    }, []);

    const toggleLang = useCallback(() => {
        const list = panelAvailableLocales.length > 0 ? panelAvailableLocales : ['en', 'ja'];
        const idx = list.indexOf(lang);
        const next = list[(idx + 1) % list.length];
        setLang(next);
    }, [lang, setLang]);

    useEffect(() => {
        if (typeof document !== 'undefined') {
            document.documentElement.lang = lang;
        }
    }, [lang]);

    useEffect(() => {
        const onStorage = (e: StorageEvent) => {
            if (e.key === STORAGE_KEY && e.newValue) {
                setLangState(e.newValue.toLowerCase());
            }
        };
        const onCustom = (e: Event) => {
            const detail = (e as CustomEvent<string | undefined>).detail;
            if (typeof detail === 'string' && detail) {
                setLangState(detail);
            } else {
                setVersion((v) => v + 1);
            }
        };
        window.addEventListener('storage', onStorage);
        window.addEventListener(I18N_EVENT, onCustom);
        return () => {
            window.removeEventListener('storage', onStorage);
            window.removeEventListener(I18N_EVENT, onCustom);
        };
    }, []);

    const t = useCallback(
        (key: string, vars?: Record<string, string | number>): string => {
            let text =
                customMessages[lang]?.[key] ??
                MESSAGES[lang]?.[key] ??
                customMessages.en?.[key] ??
                MESSAGES.en[key] ??
                key;
            if (vars) {
                for (const [k, v] of Object.entries(vars)) {
                    text = text.replaceAll(`{${k}}`, String(v));
                }
            }
            return text;
        },
        [lang],
    );

    const tLabel = useCallback(
        (enText: string): string => {
            if (customLabels[lang]?.[enText]) {
                return customLabels[lang][enText];
            }
            if (lang === 'ja') {
                return JA_LABELS[enText] ?? enText;
            }
            if (lang === 'ar') {
                return AR_LABELS[enText] ?? enText;
            }
            return enText;
        },
        [lang],
    );

    return {
        lang,
        availableLocales: panelAvailableLocales,
        setLang,
        toggleLang,
        t,
        tLabel,
    };
}
