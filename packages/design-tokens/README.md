# Soft Organic

Importa `@amuniva/design-tokens/styles.css` para usar las propiedades CSS o
`@amuniva/design-tokens` para usar los valores desde TypeScript. La fuente
Plus Jakarta Sans Variable se sirve con la SPA desde Fontsource. Los tamaños
van de 14 px para información secundaria a 40–68 px para el mensaje principal,
con tamaños fluidos para títulos. La escala de espaciado parte de 4 px. Los
radios de 12 px y 24 px distinguen controles y tarjetas. Dos sombras suaves
dan profundidad a las superficies.

## Contraste

Las relaciones siguientes se calcularon a partir de la luminancia relativa
sRGB. Para texto de tamaño normal, WCAG AA exige 4.5:1. Los bordes de controles
y el indicador de foco requieren 3:1 frente a las superficies adyacentes.

| Primer plano               | Fondo                        |                Contraste |
| -------------------------- | ---------------------------- | -----------------------: |
| Tinta `#233B32`            | Marfil `#F6F3EA`             |                  10.86:1 |
| Tinta                      | Superficie `#FFFDF8`         |                  11.85:1 |
| Tinta                      | Salvia `#A7CCB1`             |                   6.84:1 |
| Tinta                      | Durazno `#E8B6A0`            |                   6.67:1 |
| Verde `#275E4C`            | Marfil                       |                   6.78:1 |
| Verde ↔ Superficie         | Superficie ↔ Verde           |                   7.40:1 |
| Texto secundario `#52655A` | Marfil / Superficie          |          5.62:1 / 6.13:1 |
| Error `#8B312B`            | Durazno / Superficie         |          4.52:1 / 8.03:1 |
| Advertencia `#704808`      | Marfil / Superficie / Salvia | 7.23:1 / 7.89:1 / 4.55:1 |
| Borde `#738578`            | Marfil / Superficie          |          3.53:1 / 3.86:1 |
| Foco verde                 | Marfil / Superficie / Salvia | 6.78:1 / 7.40:1 / 4.27:1 |

Usa tinta como texto sobre salvia y durazno. El verde sobre salvia (4.27:1)
y sobre durazno (4.17:1) alcanza el umbral para foco o texto grande.

## Movimiento

- 120 ms para foco y respuesta de botones, 200 ms para avisos y 320 ms
  para entradas de página. Las entradas recorren hasta 6 px con una curva
  de desaceleración. Los cambios de estado usan `ease-in-out`.
- Las animaciones se limitan a opacidad y transformaciones. El botón reserva
  espacio para su indicador y se mantiene enfocable mientras envía. La
  carga se anuncia mediante `status`; el giro y el brillo ilustran los primeros
  dos ciclos y después quedan estáticos.
- Con `prefers-reduced-motion: reduce`, las duraciones y el recorrido pasan a
  cero y el giro, brillo y escala de pulsación se desactivan.
