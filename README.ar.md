# undrain

[English](README.md) · **العربية** · [Español](README.es.md)

يجد undrain ما يمنع إخلاء (drain) عقدة في Kubernetes، ويقول السبب، ويمنع الـ pods المعطلة من حجز العقدة حيث توافق أنت على ذلك.

ترقية العقدة تبدأ بإخلائها، وقد يؤخرها pod واحد ساعات. يكرر `kubectl drain` عندها جملة واحدة كل خمس ثوانٍ: `Cannot evict pod as it would violate the pod's disruption budget`. والجملة نفسها تُقال عن ميزانية تنتظر تعافي pod وعن ميزانية لا يمكن أن تتحقق أبدًا. يميّز undrain بينهما، في كل العقد، قبل أن يبدأ أحد بالإخلاء.

هو شقيق العقد لكل من [unthrottle](https://github.com/quenchworks/unthrottle) (المعالج) و[unoom](https://github.com/quenchworks/unoom) (الذاكرة) و[unevict](https://github.com/quenchworks/unevict) (القرص) و[unprobe](https://github.com/quenchworks/unprobe) (الفحوص)، وجزء من أدوات [QuenchWorks](https://quench-works.com).

## الأسباب

| السبب | ما معناه | ما الذي يفيد |
|---|---|---|
| `never allows` | يريد الـ PodDisruptionBudget بقاء كل الـ pods التي يغطيها، فيرفض حتى حين تكون كلها جاهزة. غالبًا نسخة واحدة مع `minAvailable: 1` | شغّل نسخة إضافية، أو اسمح بغياب واحدة. القرار لك وحدك |
| `unhealthy pods` | الميزانية تسمح من حيث المبدأ، لكن الـ pods الجاهزة قليلة جدًا | أصلح الـ pods. والإصلاح الاختياري يسمح بإخلاء المعطلة منها |
| `two budgets` | تغطي الـ pod أكثر من ميزانية، ولا يُخلي Kubernetes مثل هذا الـ pod | أبقِ ميزانية واحدة |
| `not counted` | لم يستطع Kubernetes حساب الميزانية | السبب مذكور في النصيحة |
| `no controller` | لا شيء سيعيد إنشاء الـ pod، فيتوقف `kubectl drain` دون `--force` | استخدم Deployment، أو اقبل أنه سيزول نهائيًا |

## جرّبه

لا يحتاج `undrain check` إلى تثبيت أي شيء في العنقود. يسرد الـ pods والـ PodDisruptionBudgets، ولا يُخلي شيئًا:

```bash
go install github.com/quenchworks/undrain/src/cmd/undrain@latest
undrain check            # every node
undrain check node-a     # one node
```

```
NODE    NAMESPACE  POD                       BUDGET     CAUSE           SINCE  ADVICE
node-a  shop       bare                      -          no controller   -      nothing recreates it: kubectl drain needs --force and deletes it for good
node-a  shop       single-74c787bc56-4rg2v   single     never allows    94s    it covers one pod and never lets it go: run two, or set maxUnavailable to 1 and accept a short stop
node-a  shop       twice-74976467d8-56wsr    twice,web  two budgets     -      Kubernetes evicts no pod with two budgets: keep one of twice, web
node-a  shop       watcher-84fd8cb58c-mfsgf  watcher    unhealthy pods  94s    0 of 2 pods are ready and 1 must stay: look at watcher-84fd8cb58c-mfsgf and 1 more; unhealthyPodEvictionPolicy AlwaysAllow lets a drain take such pods
```

ينتهي بالرمز 3 حين يوجد ما يمنع، و0 حين لا يوجد، و1 حين لم يستطع أن يعرف، فيمكن لسكربت أن يتوقف قبل بدء الترقية.

يحتفظ المشغّل بـ `DrainReport` واحد لكل ميزانية تعطل الإخلاء:

```bash
helm install undrain oci://ghcr.io/quenchworks/charts/undrain -n undrain-system --create-namespace
kubectl get drainreports -A
```

## منع الـ pods المعطلة من حجز العقدة

تحمي الميزانية افتراضيًا الـ pods غير الجاهزة أيضًا. وحين تكون الجاهزة قليلة جدًا لا يمكن إخلاء أي منها، ولا حتى المعطلة. للسماح بذلك في ميزانية واحدة:

```bash
kubectl annotate pdb/api undrain.quench-works.com/allow-unhealthy=true
# لاحقًا، لإعادة سياسة الميزانية نفسها:
kubectl annotate pdb/api undrain.quench-works.com/restore=true
```

يضبط undrain عندها `unhealthyPodEvictionPolicy: AlwaysAllow` عليها. وتبقى الـ pods الجاهزة محمية كما كانت. هذا هو الشيء الوحيد الذي يغيّره: أما `minAvailable` و`maxUnavailable` والـ selector فهي لك.

وسم Namespace يُدخل كل الميزانيات فيه التي لا تضبط المفتاح بنفسها؛ والقيمة `allow-unhealthy: "false"` على ميزانية تُخرجها. دون الموافقة، يحمل التقرير `proposedPatch`: التعديل الذي كان undrain سيطبقه. وتُحفظ السياسة السابقة في `undrain.quench-works.com/previous-policy`. وإن أعاد شخص ما أو أداة مثل Argo CD السياسة إلى ما كانت، يتركها undrain؛ فضع التغيير في المصدر أيضًا.

## ما لا يقوله

- هل تتسع عقدة أخرى للـ pods. قد ينجح الإخلاء ويتركها معلّقة.
- الـ pods التي لا يحق لأداة التحجيم التلقائي نقلها بسبب وسم. لا ينظر `kubectl drain` إلى تلك الوسوم.
- الجواب عن هذه اللحظة. تتغير الميزانيات أثناء الإخلاء مع انتقال الـ pods.

## الصلاحيات

Deployment واحد، دون وكيل على العقد ودون صلاحية الإخلاء. يسرد الـ pods والـ namespaces والـ PodDisruptionBudgets، ويكتب تقارير DrainReport وأحداثه الخاصة، ومع `operator.remediate` يعدّل الـ PodDisruptionBudgets.

## قيم المخطط

| القيمة | الافتراضي | المعنى |
|---|---|---|
| `operator.interval` | `30s` | كل كم تُقرأ الـ pods والميزانيات |
| `operator.after` | `5m` | كم يمكن أن تبقى الـ pods الجاهزة قليلة قبل الإبلاغ. يحدث ذلك للحظة في كل طرح |
| `operator.remediate` | `true` | يمنح صلاحية التعديل للإصلاح الموافق عليه؛ القيمة `false` تُبلّغ وتقترح فقط |

## التطوير

```bash
make help        # كل الأهداف
make check       # gofmt وvet والاختبارات وفحص الثغرات وفحص المخطط
make e2e         # kind: كل جواب مقابل جواب خادم الـ API نفسه، والإصلاح والاستعادة
make kind-down
```

يوثّق [DESIGN.md](DESIGN.md) السلوك الذي يقوم عليه undrain، كما شوهد على Kubernetes v1.37.0.

## الرخصة

[MIT](LICENSE)
