/**
 * "O que há de novo": shown once to everyone (app and web) after an update.
 * To announce a release, add an entry at the TOP with a new id; the newest one
 * is what people see. Write it for users, not developers.
 */
export type Release = { id: string; title: string; items: string[] }

export const CHANGELOG: Release[] = [
  {
    id: '2026-12-13-chamadas-estaveis',
    title: 'Chamadas bem mais estáveis',
    items: [
      'Oscilação de Wi-Fi ou troca de rede não derruba mais a chamada.',
      'Se a conexão cair de verdade, você volta sozinho para a chamada, com o mesmo mudo e a mesma câmera.',
      'A câmera não desliga mais do nada: se o sistema desligar, ela religa.',
      'O app ficou mais leve e não recarrega mais a tela no meio da chamada.',
      'Redes que bloqueiam chamadas (Wi-Fi de hotel, de empresa) agora têm um caminho reserva.',
      'Dá para ver o seu ping (em ms) ao lado do status da chamada.',
      'Nova opção para trocar a sua senha.',
      'Novos membros entram só por link de convite, gerado pelo dono do grupo.',
    ],
  },
]
