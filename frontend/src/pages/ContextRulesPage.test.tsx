import { render, screen, within, waitFor } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { MemoryRouter } from 'react-router-dom';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { database } from '@wailsjs/go/models';
import { useAuthStore } from '../store/authStore';
import ContextRulesPage from './ContextRulesPage';

const list = vi.hoisted(() => vi.fn());
vi.mock('@wailsjs/go/wailsapi/Settings', () => ({ ListContextRules: list, SaveContextRule: vi.fn(), DeleteContextRule: vi.fn(), SetContextRuleActive: vi.fn() }));

describe('Regras de contexto', () => {
  beforeEach(() => {
    useAuthStore.setState({ isAuthenticated:true, user:{ userId:'u',sessionId:'s' } as NonNullable<ReturnType<typeof useAuthStore.getState>['user']> });
    list.mockResolvedValue({project:'projeto',partial:false,rules:[
      database.ContextRule.createFrom({id:'plugin:a:rules/ui.mdc',origin:'plugin',source:'a',sourceLabel:'Equipe A',name:'rules/ui.mdc',patterns:['src/**'],instructions:'Use **componentes nativos**.',disabled:true}),
      database.ContextRule.createFrom({id:'plugin:b:rules/ui.mdc',origin:'plugin',source:'b',sourceLabel:'Equipe B',name:'rules/ui.mdc',patterns:['src/**'],instructions:'Outras instruções',disabled:false}),
    ]});
  });
  it('filtra a origem, expõe seu nome na grade e lê a definição externa sem editá-la', async()=>{
    const user=userEvent.setup();
    render(<MemoryRouter initialEntries={['/settings/context-rules?plugin=a']}><ContextRulesPage/></MemoryRouter>);
    const grid=await screen.findByRole('grid');
    const cell=await within(grid).findByRole('gridcell',{name:/rules\/ui.mdc/});
    expect(within(grid).getByText(/Equipe A/)).toBeInTheDocument();
    expect(within(grid).queryByText(/Equipe B/)).not.toBeInTheDocument();
    cell.focus();
    await user.keyboard('{Enter}');
    const documentRegion=await screen.findByRole('document');
    expect(within(documentRegion).getByText('componentes nativos')).toBeInTheDocument();
    expect(within(documentRegion).queryByRole('textbox')).not.toBeInTheDocument();
    await user.keyboard('{Escape}');
    await waitFor(()=>expect(screen.queryByRole('document')).not.toBeInTheDocument());
  });
});
