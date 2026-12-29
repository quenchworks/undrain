# undrain

[English](README.md) · [العربية](README.ar.md) · **Español**

undrain encuentra lo que impediría vaciar (drain) un nodo de Kubernetes, dice por qué y, donde tú lo autorizas, evita que los pods rotos retengan un nodo.

Para actualizar un nodo primero hay que vaciarlo, y un solo pod puede retenerlo durante horas. `kubectl drain` repite entonces una única frase, `Cannot evict pod as it would violate the pod's disruption budget`, cada cinco segundos. La frase es la misma para un presupuesto que espera a que un pod se recupere y para uno que nunca podrá cumplirse. undrain los distingue, en todos los nodos, antes de que nadie empiece.

Es el hermano de nodos de [unthrottle](https://github.com/quenchworks/unthrottle) (CPU), [unoom](https://github.com/quenchworks/unoom) (memoria), [unevict](https://github.com/quenchworks/unevict) (disco) y [unprobe](https://github.com/quenchworks/unprobe) (sondas), y parte de las herramientas de [QuenchWorks](https://quench-works.com).

## Causas

| Causa | Qué significa | Qué ayuda |
|---|---|---|
| `never allows` | El PodDisruptionBudget quiere que se queden todos sus pods, así que se niega incluso cuando todos están listos. A menudo, una réplica con `minAvailable: 1` | Una réplica más, o permitir que falte una. Solo tú puedes decidirlo |
| `unhealthy pods` | El presupuesto lo permitiría, pero hay muy pocos pods listos | Reparar los pods. El arreglo opcional permite retirar los rotos |
| `two budgets` | Más de un presupuesto cubre el pod, y Kubernetes no desaloja un pod así | Dejar un solo presupuesto |
| `not counted` | Kubernetes no pudo calcular el presupuesto | El motivo está en el consejo |
| `no controller` | Nada volvería a crear el pod, así que `kubectl drain` se detiene sin `--force` | Usar un Deployment, o aceptar que se pierde |

## Probarlo

`undrain check` no necesita nada instalado en el clúster. Lista pods y PodDisruptionBudgets, y no desaloja nada:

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

Termina con 3 cuando algo bloquea, 0 cuando nada lo hace y 1 cuando no pudo saberlo, para que un script se detenga antes de la actualización.

El operador mantiene un `DrainReport` por cada presupuesto que retiene nodos:

```bash
helm install undrain oci://ghcr.io/quenchworks/charts/undrain -n undrain-system --create-namespace
kubectl get drainreports -A
```

## Que los pods rotos no retengan un nodo

Por defecto, un presupuesto protege también a los pods que no están listos. Cuando hay muy pocos listos, no se puede retirar ninguno, ni siquiera los rotos. Para permitirlo en un presupuesto:

```bash
kubectl annotate pdb/api undrain.quench-works.com/allow-unhealthy=true
# más tarde, para devolver la política propia del presupuesto:
kubectl annotate pdb/api undrain.quench-works.com/restore=true
```

undrain le pone entonces `unhealthyPodEvictionPolicy: AlwaysAllow`. Los pods listos siguen igual de protegidos. Es lo único que cambia: `minAvailable`, `maxUnavailable` y el selector son tuyos.

Anotar un Namespace autoriza todos sus presupuestos que no fijen la clave por su cuenta; `allow-unhealthy: "false"` en un presupuesto lo excluye. Sin autorización, el informe lleva `proposedPatch`, el parche que undrain aplicaría. La política anterior se guarda en `undrain.quench-works.com/previous-policy`. Si alguien, o una herramienta como Argo CD, devuelve la política, undrain la deja; pon el cambio también en el origen.

## Lo que no dice

- Si los pods caben en otro nodo. El vaciado puede terminar bien y dejarlos pendientes.
- Los pods que un autoscaler no puede mover por una anotación. `kubectl drain` no las mira.
- La respuesta vale para este momento. Durante un vaciado los presupuestos cambian.

## Permisos

Un Deployment, sin agente en los nodos y sin permiso para desalojar. Lista pods, namespaces y PodDisruptionBudgets, escribe sus propios DrainReports y eventos y, con `operator.remediate`, modifica PodDisruptionBudgets.

## Valores del chart

| Valor | Por defecto | Significado |
|---|---|---|
| `operator.interval` | `30s` | Cada cuánto se leen pods y presupuestos |
| `operator.after` | `5m` | Cuánto tiempo puede haber pocos pods listos antes de informar. Un despliegue lo hace por un momento |
| `operator.remediate` | `true` | Concede el permiso de modificación para el arreglo; `false` solo informa y propone |

## Desarrollo

```bash
make help        # todos los objetivos
make check       # gofmt, vet, pruebas, escaneo de CVE, lint del chart
make e2e         # kind: cada respuesta frente a la del propio API server, el arreglo, la restauración
make kind-down
```

[DESIGN.md](DESIGN.md) recoge el comportamiento en que se basa undrain, visto en Kubernetes v1.37.0.

## Licencia

[MIT](LICENSE)
